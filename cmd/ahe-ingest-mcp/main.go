package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpcorerecords"
	"os"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/dbrole"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestionmcp"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpadmin"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpcontradictions"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpendpoints"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpgovernance"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpinitiallineage"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcprelations"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpstdio"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpsupersession"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/runtimeauth"
	"github.com/Yui-Qi-Tang/ahe-mcp/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

const version = "dev"

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) > 0 {
		if args[0] == "-h" || args[0] == "--help" {
			fmt.Fprintln(os.Stdout, "Usage: ahe-ingest-mcp")
			fmt.Fprintln(os.Stdout, "")
			fmt.Fprintln(os.Stdout, "Environment:")
			fmt.Fprintln(os.Stdout, "  DATABASE_DSN  PostgreSQL DSN for the authoritative AHE store")
			fmt.Fprintln(os.Stdout, "  AHE_RUNTIME_PRINCIPAL_ID  Launcher-fixed identity (not proof of human review)")
			fmt.Fprintln(os.Stdout, "  AHE_RUNTIME_PROFILE       contradiction-reviewer, contradiction-withdrawal-reviewer, contradiction-reopening-reviewer, withdrawal-reviewer, source-assessment-reviewer, core-records, intake, source-claim-reviewer, relation-reviewer, endpoint-reviewer, historical-derivation-reviewer, repository-intake or supersession-reviewer, initial-lineage-reviewer (legacy writers remain disabled)")
			fmt.Fprintln(os.Stdout, "  AHE_DATABASE_ROLE         Installed matching NOLOGIN role")
			fmt.Fprintln(os.Stdout, "  AHE_DATABASE_SCHEMA       Explicit authoritative schema")
			fmt.Fprintln(os.Stdout, "")
			fmt.Fprintln(os.Stdout, "The database schema must be current; run ahe-migrate before startup.")
			return nil
		}
		return fmt.Errorf("unknown argument %q", args[0])
	}
	principal, err := runtimeauth.NewPrincipal(os.Getenv("AHE_RUNTIME_PRINCIPAL_ID"))
	if err != nil {
		return fmt.Errorf("configuring ingestion runtime identity: %w", err)
	}
	profile, err := mcpadmin.ParseRuntimeProfile(os.Getenv("AHE_RUNTIME_PROFILE"))
	if err != nil {
		return err
	}
	var databaseProfile dbrole.Profile
	switch profile {
	case mcpadmin.RuntimeProfileContradictionReviewer:
		databaseProfile = dbrole.ProfileContradictionReviewer
	case mcpadmin.RuntimeProfileWithdrawalReviewer:
		databaseProfile = dbrole.ProfileWithdrawalReviewer
	case mcpadmin.RuntimeProfileSourceAssessmentReviewer:
		databaseProfile = dbrole.ProfileSourceAssessmentReviewer
	case mcpadmin.RuntimeProfileContradictionWithdrawal:
		databaseProfile = dbrole.ProfileContradictionWithdrawalReviewer
	case mcpadmin.RuntimeProfileContradictionReopening:
		databaseProfile = dbrole.ProfileContradictionReopeningReviewer
	case mcpadmin.RuntimeProfileInitialLineageReviewer:
		databaseProfile = dbrole.ProfileInitialLineageReviewer
	case mcpadmin.RuntimeProfileSupersessionReviewer:
		databaseProfile = dbrole.ProfileSupersessionReviewer
	case mcpadmin.RuntimeProfileCoreRecords:
		databaseProfile = dbrole.ProfileCoreRecords
	case mcpadmin.RuntimeProfileIntake:
		databaseProfile = dbrole.ProfileIntake
	case mcpadmin.RuntimeProfileEndpointReviewer:
		databaseProfile = dbrole.ProfileEndpointReviewer
	case mcpadmin.RuntimeProfileHistoricalReviewer:
		databaseProfile = dbrole.ProfileHistoricalDerivationReviewer
	case mcpadmin.RuntimeProfileRepositoryIntake:
		databaseProfile = dbrole.ProfileRepositoryIntake
	case mcpadmin.RuntimeProfileRelationReviewer:
		databaseProfile = dbrole.ProfileRelationReviewer
	case mcpadmin.RuntimeProfileSourceClaimReviewer:
		databaseProfile = dbrole.ProfileSourceClaimReviewer
	default:
		return errors.New("legacy writer runtime profiles are not enabled until their database authority companions are qualified")
	}
	databaseURL := os.Getenv("DATABASE_DSN")
	if databaseURL == "" {
		return errors.New("DATABASE_DSN is required")
	}
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return errors.New("invalid postgres configuration")
	}
	pool, _, err := dbrole.OpenRuntimePool(ctx, config, dbrole.RuntimePoolInput{
		Role:    os.Getenv("AHE_DATABASE_ROLE"),
		Schema:  os.Getenv("AHE_DATABASE_SCHEMA"),
		Profile: databaseProfile,
	})
	if err != nil {
		return fmt.Errorf("opening ingestion database role: %w", err)
	}
	defer pool.Close()
	if _, err := migrations.VerifyCurrentInSchema(ctx, pool, os.Getenv("AHE_DATABASE_SCHEMA")); err != nil {
		return fmt.Errorf("verifying database schema: %w", err)
	}

	if profile == mcpadmin.RuntimeProfileWithdrawalReviewer || profile == mcpadmin.RuntimeProfileSourceAssessmentReviewer || profile == mcpadmin.RuntimeProfileContradictionWithdrawal || profile == mcpadmin.RuntimeProfileContradictionReopening {
		backend, err := mcpgovernance.NewBackend(pool, principal, string(profile))
		if err != nil {
			return err
		}
		server, err := mcpstdio.NewServer("ahe-ingest-mcp", version, backend)
		if err != nil {
			return err
		}
		return server.Serve(ctx, os.Stdin, os.Stdout)
	}
	if profile == mcpadmin.RuntimeProfileContradictionReviewer {
		backend, err := mcpcontradictions.NewBackend(pool, principal)
		if err != nil {
			return err
		}
		server, err := mcpstdio.NewServer("ahe-ingest-mcp", version, backend)
		if err != nil {
			return err
		}
		return server.Serve(ctx, os.Stdin, os.Stdout)
	}
	if profile == mcpadmin.RuntimeProfileInitialLineageReviewer {
		backend, err := mcpinitiallineage.NewBackend(pool, principal)
		if err != nil {
			return err
		}
		server, err := mcpstdio.NewServer("ahe-ingest-mcp", version, backend)
		if err != nil {
			return err
		}
		return server.Serve(ctx, os.Stdin, os.Stdout)
	}
	if profile == mcpadmin.RuntimeProfileSupersessionReviewer {
		backend, err := mcpsupersession.NewBackend(pool, principal)
		if err != nil {
			return err
		}
		server, err := mcpstdio.NewServer("ahe-ingest-mcp", version, backend)
		if err != nil {
			return err
		}
		return server.Serve(ctx, os.Stdin, os.Stdout)
	}

	if profile == mcpadmin.RuntimeProfileCoreRecords {
		backend, err := mcpcorerecords.NewBackend(pool, principal)
		if err != nil {
			return err
		}
		server, err := mcpstdio.NewServer("ahe-ingest-mcp", version, backend)
		if err != nil {
			return err
		}
		return server.Serve(ctx, os.Stdin, os.Stdout)
	}

	if profile == mcpadmin.RuntimeProfileEndpointReviewer || profile == mcpadmin.RuntimeProfileHistoricalReviewer || profile == mcpadmin.RuntimeProfileRepositoryIntake {
		backend, err := mcpendpoints.NewBackend(pool, principal, string(profile), os.Getenv("AHE_REPOSITORY_ROOT"), os.Getenv("AHE_REPOSITORY_ID"))
		if err != nil {
			return err
		}
		server, err := mcpstdio.NewServer("ahe-ingest-mcp", version, backend)
		if err != nil {
			return err
		}
		return server.Serve(ctx, os.Stdin, os.Stdout)
	}
	if profile == mcpadmin.RuntimeProfileRelationReviewer {
		backend, err := mcprelations.NewBackend(pool, principal)
		if err != nil {
			return err
		}
		server, err := mcpstdio.NewServer("ahe-ingest-mcp", version, backend)
		if err != nil {
			return err
		}
		return server.Serve(ctx, os.Stdin, os.Stdout)
	}
	var ingest *evidenceingestionmcp.Server
	if profile == mcpadmin.RuntimeProfileSourceClaimReviewer {
		ingest, err = evidenceingestionmcp.NewSourceClaimReviewerServer(pool, principal)
	} else {
		ingest, err = evidenceingestionmcp.NewServer(pool)
	}
	if err != nil {
		return err
	}
	var backend mcpstdio.Backend = mcpadmin.NewBackend(ingest)
	if profile == mcpadmin.RuntimeProfileIntake {
		ingress, err := mcpadmin.NewSourceIngressBackend(ctx, backend)
		if err != nil {
			return err
		}
		defer ingress.Close()
		backend = ingress
	}
	// Authorization surrounds the queue so denied calls cannot enter it.
	authorized, err := mcpadmin.NewAuthorizedBackend(backend, principal, profile)
	if err != nil {
		return err
	}
	server, err := mcpstdio.NewServer("ahe-ingest-mcp", version, authorized)
	if err != nil {
		return err
	}
	return server.Serve(ctx, os.Stdin, os.Stdout)
}
