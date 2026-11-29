package evidencequerymcp

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidencegraph"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestion"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceprojection"
)

const (
	canonicalReadViewCacheCapacity = 16
	// CanonicalReadViewQuerySchemaV1 identifies the bounded external read-view response.
	CanonicalReadViewQuerySchemaV1 = "canonical-read-view-query-v1"
)

// OpenCanonicalReadViewRequest selects one bounded PostgreSQL canonical graph
// view. Every budget is explicit; no process-global freshness cache is used.
type OpenCanonicalReadViewRequest struct {
	UseStateMode UseStateMode                          `json:"use_state_mode,omitempty"`
	RootNodeIDs  []string                              `json:"root_node_ids"`
	Relations    []evidencegraph.CanonicalEdgeRelation `json:"relations"`
	MaxDepth     int                                   `json:"max_depth"`
	MaxNodes     int                                   `json:"max_nodes"`
	MaxEdges     int                                   `json:"max_edges"`
}

// CanonicalReadViewDescriptor preserves the exact bounded scope associated
// with an external read handle.
type CanonicalReadViewDescriptor struct {
	GovernanceDigest              string                                `json:"governance_digest,omitempty"`
	Handle                        string                                `json:"handle"`
	SnapshotID                    string                                `json:"snapshot_id"`
	RootNodeIDs                   []string                              `json:"root_node_ids"`
	Relations                     []evidencegraph.CanonicalEdgeRelation `json:"relations"`
	MaxDepth                      int                                   `json:"max_depth"`
	MaxNodes                      int                                   `json:"max_nodes"`
	MaxEdges                      int                                   `json:"max_edges"`
	NodeCount                     int                                   `json:"node_count"`
	EdgeCount                     int                                   `json:"edge_count"`
	Truncated                     bool                                  `json:"truncated"`
	GlobalAbsenceInferenceAllowed bool                                  `json:"global_absence_inference_allowed"`
}

// OpenCanonicalReadViewResponse returns the immutable bounded artifact and a
// handle for repeated path and diagnostics reads against the same materialized
// view.
type OpenCanonicalReadViewResponse struct {
	UseStateSummary *UseStateSummary                         `json:"use_state_summary,omitempty"`
	UseState        *evidenceingestion.EvidenceUseProjection `json:"use_state,omitempty"`
	SchemaVersion   string                                   `json:"schema_version"`
	View            CanonicalReadViewDescriptor              `json:"view"`
	Artifact        evidencegraph.CanonicalArtifact          `json:"artifact"`
}

// FindCanonicalPathRequest asks for a relation-scoped path inside one opened
// read view.
type FindCanonicalPathRequest struct {
	Handle     string                                `json:"handle"`
	FromNodeID string                                `json:"from_node_id"`
	ToNodeID   string                                `json:"to_node_id"`
	Relations  []evidencegraph.CanonicalEdgeRelation `json:"relations"`
}

// FindCanonicalPathResponse preserves the view and relation scope required to
// interpret either a positive witness or an in-view miss.
type FindCanonicalPathResponse struct {
	SchemaVersion string                                `json:"schema_version"`
	View          CanonicalReadViewDescriptor           `json:"view"`
	RelationScope []evidencegraph.CanonicalEdgeRelation `json:"relation_scope"`
	Witness       evidenceprojection.PathWitness        `json:"witness"`
}

// GetCanonicalTopologyDiagnosticsRequest selects one previously opened view.
type GetCanonicalTopologyDiagnosticsRequest struct {
	Handle string `json:"handle"`
}

// GetCanonicalTopologyDiagnosticsResponse reports structural diagnostics only;
// it does not assess whether evidence is true or admissible.
type GetCanonicalTopologyDiagnosticsResponse struct {
	SchemaVersion    string                                 `json:"schema_version"`
	View             CanonicalReadViewDescriptor            `json:"view"`
	Diagnostics      evidenceprojection.TopologyDiagnostics `json:"diagnostics"`
	ConflictClusters []evidenceprojection.ConflictCluster   `json:"conflict_clusters"`
}

// pathRelationScope reports the relation set FindPath searched: FindPath
// already rejected unknown relations, then deduplicates and sorts them.
func pathRelationScope(relations []evidencegraph.CanonicalEdgeRelation) []evidencegraph.CanonicalEdgeRelation {
	scope := slices.Clone(relations)
	slices.Sort(scope)
	return slices.Compact(scope)
}

type cachedCanonicalReadView struct {
	handle   string
	owner    string
	view     evidenceingestion.CanonicalReadView
	topology *evidenceprojection.PreparedTopology
}

type canonicalReadViewOwnerContextKey struct{}

// BindCanonicalReadViewOwner fixes the owner supplied by the trusted runtime,
// replacing any inbound context value. Tool payloads must never supply it.
func BindCanonicalReadViewOwner(ctx context.Context, owner string) (context.Context, error) {
	if ctx == nil || owner == "" || owner != strings.TrimSpace(owner) || !utf8.ValidString(owner) || len(owner) > 512 {
		return nil, errors.New("canonical read view requires a context and a normalized owner of 1 to 512 UTF-8 bytes")
	}
	return context.WithValue(ctx, canonicalReadViewOwnerContextKey{}, owner), nil
}

func canonicalReadViewOwner(ctx context.Context) (string, error) {
	if ctx != nil {
		if owner, ok := ctx.Value(canonicalReadViewOwnerContextKey{}).(string); ok && owner != "" {
			return owner, nil
		}
	}
	return "", errors.New("canonical read view owner is not bound by the query runtime")
}

// CanonicalReadViewOwnerMatches checks a trusted owner without exposing it.
func CanonicalReadViewOwnerMatches(ctx context.Context, owner string) bool {
	bound, err := canonicalReadViewOwner(ctx)
	return err == nil && bound == owner
}

type canonicalReadViewCacheKey struct {
	owner  string
	handle string
}

type canonicalReadViewCacheEntry struct {
	view *cachedCanonicalReadView
}

type canonicalReadViewCache struct {
	mu       sync.Mutex
	capacity int
	entries  map[canonicalReadViewCacheKey]*list.Element
	order    *list.List
}

func newCanonicalReadViewCache(capacity int) *canonicalReadViewCache {
	if capacity < 1 {
		capacity = 1
	}
	return &canonicalReadViewCache{
		capacity: capacity,
		entries:  make(map[canonicalReadViewCacheKey]*list.Element, capacity),
		order:    list.New(),
	}
}

func (c *canonicalReadViewCache) put(view *cachedCanonicalReadView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := canonicalReadViewCacheKey{owner: view.owner, handle: view.handle}
	if existing, ok := c.entries[key]; ok {
		existing.Value.(*canonicalReadViewCacheEntry).view = view
		c.order.MoveToFront(existing)
		return
	}
	element := c.order.PushFront(&canonicalReadViewCacheEntry{view: view})
	c.entries[key] = element
	if c.order.Len() <= c.capacity {
		return
	}
	evicted := c.order.Back()
	evictedView := evicted.Value.(*canonicalReadViewCacheEntry).view
	delete(c.entries, canonicalReadViewCacheKey{owner: evictedView.owner, handle: evictedView.handle})
	c.order.Remove(evicted)
}

func (c *canonicalReadViewCache) get(owner, handle string) (*cachedCanonicalReadView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.entries[canonicalReadViewCacheKey{owner: owner, handle: handle}]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(element)
	return element.Value.(*canonicalReadViewCacheEntry).view, true
}

// OpenCanonicalReadView materializes one immutable view from PostgreSQL and
// retains it only in this server instance for repeated external reads.
func (s *Server) OpenCanonicalReadView(
	ctx context.Context,
	req OpenCanonicalReadViewRequest,
) (OpenCanonicalReadViewResponse, error) {
	if err := req.UseStateMode.validate(); err != nil {
		return OpenCanonicalReadViewResponse{}, err
	}
	owner, err := canonicalReadViewOwner(ctx)
	if err != nil {
		return OpenCanonicalReadViewResponse{}, &ToolError{Code: toolErrorInternal, Message: err.Error(), cause: err}
	}
	view, err := s.core.ReadCanonicalGraphView(ctx, evidenceingestion.CanonicalReadInput{
		RootNodeIDs: req.RootNodeIDs,
		Relations:   req.Relations,
		MaxDepth:    req.MaxDepth,
		MaxNodes:    req.MaxNodes,
		MaxEdges:    req.MaxEdges,
	})
	if err != nil {
		return OpenCanonicalReadViewResponse{}, mapToolError(err)
	}
	topology, err := evidenceprojection.PrepareTopology(view.Artifact)
	if err != nil {
		return OpenCanonicalReadViewResponse{}, &ToolError{
			Code:    toolErrorInternal,
			Message: fmt.Sprintf("preparing canonical read topology: %v", err),
			cause:   err,
		}
	}
	handle, err := canonicalReadViewHandle(owner, view)
	if err != nil {
		return OpenCanonicalReadViewResponse{}, &ToolError{
			Code:    toolErrorInternal,
			Message: err.Error(),
			cause:   err,
		}
	}
	cached := &cachedCanonicalReadView{
		handle:   handle,
		owner:    owner,
		view:     view,
		topology: topology,
	}
	s.readViews.put(cached)
	response := OpenCanonicalReadViewResponse{
		SchemaVersion: CanonicalReadViewQuerySchemaV1,
		UseState:      view.UseState,
		View:          canonicalReadViewDescriptor(cached),
		Artifact:      view.Artifact,
	}
	if req.UseStateMode == UseStateAssessmentOnly {
		response.UseStateSummary = summarizeUseState(view.UseState)
		response.UseState = nil
	}
	return response, nil
}

// FindCanonicalPath reads an already-materialized immutable view without
// another PostgreSQL round trip.
func (s *Server) FindCanonicalPath(ctx context.Context, req FindCanonicalPathRequest) (FindCanonicalPathResponse, error) {
	cached, err := s.cachedCanonicalReadView(ctx, req.Handle)
	if err != nil {
		return FindCanonicalPathResponse{}, err
	}
	witness, err := cached.topology.FindPath(evidenceprojection.PathQuery{
		FromNodeID: req.FromNodeID,
		ToNodeID:   req.ToNodeID,
		Relations:  req.Relations,
	})
	if err != nil {
		return FindCanonicalPathResponse{}, &ToolError{
			Code:    toolErrorInvalidRequest,
			Message: err.Error(),
			cause:   err,
		}
	}
	return FindCanonicalPathResponse{
		SchemaVersion: CanonicalReadViewQuerySchemaV1,
		View:          canonicalReadViewDescriptor(cached),
		RelationScope: pathRelationScope(req.Relations),
		Witness:       witness,
	}, nil
}

// GetCanonicalTopologyDiagnostics reads cached structural diagnostics without
// another PostgreSQL round trip.
func (s *Server) GetCanonicalTopologyDiagnostics(
	ctx context.Context,
	req GetCanonicalTopologyDiagnosticsRequest,
) (GetCanonicalTopologyDiagnosticsResponse, error) {
	cached, err := s.cachedCanonicalReadView(ctx, req.Handle)
	if err != nil {
		return GetCanonicalTopologyDiagnosticsResponse{}, err
	}
	return GetCanonicalTopologyDiagnosticsResponse{
		SchemaVersion:    CanonicalReadViewQuerySchemaV1,
		View:             canonicalReadViewDescriptor(cached),
		Diagnostics:      cached.topology.Diagnostics(),
		ConflictClusters: cached.topology.ConflictClusters(),
	}, nil
}

func (s *Server) cachedCanonicalReadView(ctx context.Context, handle string) (*cachedCanonicalReadView, error) {
	owner, err := canonicalReadViewOwner(ctx)
	if err != nil {
		return nil, &ToolError{Code: toolErrorInternal, Message: err.Error(), cause: err}
	}
	handle = strings.TrimSpace(handle)
	if handle == "" {
		return nil, &ToolError{Code: toolErrorInvalidRequest, Message: "handle is required"}
	}
	cached, ok := s.readViews.get(owner, handle)
	if !ok {
		return nil, &ToolError{
			Code:    toolErrorReadViewMissing,
			Message: "canonical read view is unavailable or was evicted; open it again",
		}
	}
	return cached, nil
}

func canonicalReadViewDescriptor(cached *cachedCanonicalReadView) CanonicalReadViewDescriptor {
	digest := ""
	if cached.view.UseState != nil {
		digest = cached.view.UseState.Assessment.StateDigest
	}
	return CanonicalReadViewDescriptor{
		GovernanceDigest:              digest,
		Handle:                        cached.handle,
		SnapshotID:                    cached.view.Artifact.SnapshotID,
		RootNodeIDs:                   append([]string(nil), cached.view.RootNodeIDs...),
		Relations:                     append([]evidencegraph.CanonicalEdgeRelation(nil), cached.view.Relations...),
		MaxDepth:                      cached.view.MaxDepth,
		MaxNodes:                      cached.view.MaxNodes,
		MaxEdges:                      cached.view.MaxEdges,
		NodeCount:                     len(cached.view.Artifact.Nodes),
		EdgeCount:                     len(cached.view.Artifact.Edges),
		Truncated:                     cached.view.Truncated,
		GlobalAbsenceInferenceAllowed: false,
	}
}

func canonicalReadViewHandle(owner string, view evidenceingestion.CanonicalReadView) (string, error) {
	if owner == "" {
		return "", errors.New("canonical read view owner is required")
	}
	digest := ""
	if view.UseState != nil {
		var err error
		digest, err = view.UseState.Snapshot.Digest()
		if err != nil {
			return "", err
		}
	}
	identity := struct {
		GovernanceDigest string                                `json:"governance_digest,omitempty"`
		Owner            string                                `json:"owner"`
		SnapshotID       string                                `json:"snapshot_id"`
		RootNodeIDs      []string                              `json:"root_node_ids"`
		Relations        []evidencegraph.CanonicalEdgeRelation `json:"relations"`
		MaxDepth         int                                   `json:"max_depth"`
		MaxNodes         int                                   `json:"max_nodes"`
		MaxEdges         int                                   `json:"max_edges"`
		Truncated        bool                                  `json:"truncated"`
	}{
		GovernanceDigest: digest,
		Owner:            owner,
		SnapshotID:       view.Artifact.SnapshotID,
		RootNodeIDs:      view.RootNodeIDs,
		Relations:        view.Relations,
		MaxDepth:         view.MaxDepth,
		MaxNodes:         view.MaxNodes,
		MaxEdges:         view.MaxEdges,
		Truncated:        view.Truncated,
	}
	data, err := json.Marshal(identity)
	if err != nil {
		return "", fmt.Errorf("encoding canonical read view handle: %w", err)
	}
	if identity.SnapshotID == "" {
		return "", errors.New("canonical read view snapshot_id is required")
	}
	hash := sha256.Sum256(data)
	return "canonical-read-view:" + hex.EncodeToString(hash[:]), nil
}
