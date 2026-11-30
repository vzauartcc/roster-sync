package sync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/vzauartcc/roster-sync/internal/vatusa"
	"github.com/vzauartcc/roster-sync/internal/zau"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// homeMembership is the VATUSA membership value for home controllers.
const homeMembership = "home"

var (
	ErrEmptyVatusaRoster = errors.New("empty VATUSA roster")
	ErrEmptyZauRoster    = errors.New("empty ZAU roster")
	errUnknownOperation  = errors.New("unknown operation kind")
)

// Run performs a single roster sync: fetch both rosters, compute the plan,
// and apply it. Fetch failures for the rosters are fatal; a role-fetch
// failure degrades gracefully (the sync proceeds without role updates).
// A fully-empty roster from either source aborts the sync as a safety guard
// against mass changes.
func Run(
	ctx context.Context,
	vatusaClient *vatusa.Client,
	zauClient *zau.Client,
	now time.Time,
) (Result, error) {
	vatusaControllers, err := vatusaClient.FetchRoster(ctx)
	if err != nil {
		return Result{}, err
	}

	zauRoster, err := zauClient.FetchRoster(ctx)
	if err != nil {
		return Result{}, err
	}

	if len(vatusaControllers) == 0 {
		return Result{}, ErrEmptyVatusaRoster
	}

	if len(zauRoster.Home) == 0 && len(zauRoster.Visiting) == 0 && len(zauRoster.Removed) == 0 {
		return Result{}, ErrEmptyZauRoster
	}

	staff, err := vatusaClient.FetchFacilityInfo(ctx)
	if err != nil {
		slog.WarnContext(ctx, "failed to fetch staff roster, continuing without staff sync", "error", err)

		staff = &vatusa.FacilityInfo{
			ATM:  0,
			DATM: 0,
			TA:   0,
			EC:   0,
			FE:   0,
			WM:   0,
		}
	}

	availableRoles, err := zauClient.FetchRoles(ctx)
	if err != nil {
		slog.WarnContext(ctx, "failed to fetch ZAU roles, continuing without role sync", "error", err)

		availableRoles = []string{}
	}

	ops := Plan(zauRoster, vatusaControllers, availableRoles, *staff, now)

	aceCIDs, err := vatusaClient.FetchACE(ctx)
	if err != nil {
		slog.WarnContext(ctx, "failed to fetch VATUSA ACE roster, continuing without ACE sync", "error", err)
	} else {
		ops = append(ops, PlanACE(zauRoster, aceCIDs, availableRoles)...)
	}

	result := apply(ctx, zauClient, ops, now)

	return result, nil
}

func apply(ctx context.Context, zauClient *zau.Client, ops []Operation, now time.Time) Result {
	var result Result

	tracer := otel.Tracer("github.com/vzauartcc/roster-sync/internal/sync")

	for i, operation := range ops {
		opCtx, span := tracer.Start(ctx, "sync.apply_operation",
			trace.WithAttributes(
				attribute.String("sync.op", operation.Kind.String()),
				attribute.Int("controller.cid", operation.CID),
				attribute.Int("sync.index", i+1),
				attribute.Int("sync.total", len(ops)),
			),
		)

		var err error

		switch operation.Kind {
		case OpCreate:
			vUser := operation.VUser

			err = zauClient.CreateUser(
				opCtx,
				vUser.CID,
				vUser.FName,
				vUser.LName,
				vUser.Email,
				vUser.BroadcastOptedIn,
				vUser.NamePrivacyEnabled,
				vUser.Rating,
				vUser.Facility,
				true,
				vUser.Membership != homeMembership,
				vUser.FacilityJoinDate,
				operation.Roles,
			)
			if err == nil {
				result.Added++
			}
		case OpUpdateCore:
			vUser := operation.VUser

			err = zauClient.SetCoreDetails(
				opCtx,
				vUser.CID,
				vUser.FName,
				vUser.LName,
				vUser.Email,
				vUser.BroadcastOptedIn,
				vUser.NamePrivacyEnabled,
			)
			if err == nil {
				result.UpdatedCore++
			}
		case OpUpdateMembership:
			vUser := operation.VUser

			err = zauClient.SetHomeController(opCtx, vUser.CID, true, vUser.FacilityJoinDate)
			if err == nil {
				result.MadeMember++
			}
		case OpUpdateVisit:
			vUser := operation.VUser

			err = zauClient.SetVisitingController(
				opCtx,
				vUser.CID,
				vUser.Membership != homeMembership,
				vUser.Facility,
			)
			if err == nil {
				result.MadeVisitor++
			}
		case OpUpdateRating:
			vUser := operation.VUser

			err = zauClient.SetRating(opCtx, vUser.CID, vUser.Rating)
			if err == nil {
				result.UpdatedRating++
			}
		case OpUpdateRoles:
			err = zauClient.SetRoles(opCtx, operation.CID, operation.Roles)
			if err == nil {
				result.UpdatedRoles++
			}
		case OpRemoveMember:
			err = zauClient.SetHomeController(opCtx, operation.CID, false, now)
			if err == nil {
				result.RemovedMember++
			}
		case OpRemoveCerts:
			err = zauClient.RemoveCerts(opCtx, operation.CID)
			if err == nil {
				result.CertsRemoved++
			}
		case OpAddACE:
			err = zauClient.SetRoles(opCtx, operation.CID, operation.Roles)
			if err == nil {
				result.ACEGrants++
			}
		default:
			err = fmt.Errorf("%w %d", errUnknownOperation, operation.Kind)
		}

		logAttrs := []any{
			"op", operation.Kind.String(),
			"cid", operation.CID,
			"index", i + 1,
			"total", len(ops),
		}

		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			slog.ErrorContext(opCtx, "failed to apply operation", append(logAttrs, "error", err)...)
		} else {
			span.SetStatus(codes.Ok, "")
			slog.InfoContext(opCtx, "applied operation", logAttrs...)
		}

		span.End()
	}

	return result
}
