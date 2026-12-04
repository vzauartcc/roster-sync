package sync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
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

	slog.InfoContext(ctx, "sync plan computed", planLogAttrs(ops)...)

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

		logAttrs := operationLogAttrs(operation)
		logAttrs = append(logAttrs, "index", i+1, "total", len(ops))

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

func planLogAttrs(ops []Operation) []any {
	counts := make(map[OperationKind]int, len(ops))
	for _, operation := range ops {
		counts[operation.Kind]++
	}

	attrs := []any{"total", len(ops)}

	kinds := []OperationKind{
		OpCreate,
		OpUpdateCore,
		OpUpdateMembership,
		OpUpdateVisit,
		OpUpdateRating,
		OpUpdateRoles,
		OpRemoveMember,
		OpRemoveCerts,
		OpAddACE,
	}

	for _, kind := range kinds {
		if count := counts[kind]; count > 0 {
			attrs = append(attrs, kind.String(), count)
		}
	}

	return attrs
}

func operationLogAttrs(operation Operation) []any {
	attrs := []any{
		"op", operation.Kind.String(),
		"cid", operation.CID,
	}

	switch operation.Kind {
	case OpCreate:
		attrs = append(attrs,
			"rating", operation.VUser.Rating,
			"homeFacility", operation.VUser.Facility,
			"visitor", operation.VUser.Membership != homeMembership,
			"roles", operation.Roles,
		)

		if !operation.VUser.FacilityJoinDate.IsZero() {
			attrs = append(attrs, "joinDate", operation.VUser.FacilityJoinDate.Format(time.RFC3339))
		}
	case OpUpdateCore:
		attrs = append(attrs, "changed", changedCoreFields(operation.VUser, operation.ZUser))
	case OpUpdateMembership:
		attrs = append(attrs, "member", true)

		if !operation.VUser.FacilityJoinDate.IsZero() {
			attrs = append(attrs, "joinDate", operation.VUser.FacilityJoinDate.Format(time.RFC3339))
		}
	case OpUpdateVisit:
		attrs = append(attrs,
			"visitor", operation.VUser.Membership != homeMembership,
			"homeFacility", operation.VUser.Facility,
		)
	case OpUpdateRating:
		attrs = append(attrs, "from", operation.ZUser.Rating, "to", operation.VUser.Rating)
	case OpUpdateRoles:
		attrs = append(attrs, "roles", operation.Roles)

		if added := roleDifference(operation.ZUser.RoleCodes, operation.Roles); len(added) > 0 {
			attrs = append(attrs, "added", added)
		}
	case OpRemoveMember:
		attrs = append(attrs, "member", false)
	case OpRemoveCerts:
		if len(operation.ZUser.CertCodes) > 0 {
			attrs = append(attrs, "certs", operation.ZUser.CertCodes)
		}
	case OpAddACE:
		attrs = append(attrs, "roles", operation.Roles)

		if added := roleDifference(operation.ZUser.RoleCodes, operation.Roles); len(added) > 0 {
			attrs = append(attrs, "added", added)
		}
	}

	return attrs
}

func changedCoreFields(vUser vatusa.Controller, zUser zau.User) []string {
	fields := make([]string, 0, 5)

	if vUser.FName != zUser.FName {
		fields = append(fields, "fname")
	}

	if vUser.LName != zUser.LName {
		fields = append(fields, "lname")
	}

	if vUser.Email != zUser.Email {
		fields = append(fields, "email")
	}

	if vUser.BroadcastOptedIn != zUser.FlagBroadcastOptedIn {
		fields = append(fields, "broadcast")
	}

	if vUser.NamePrivacyEnabled != zUser.UseNamePrivacy {
		fields = append(fields, "name_privacy")
	}

	return fields
}

func roleDifference(existing, desired []string) []string {
	existingSet := make(map[string]bool, len(existing))
	for _, role := range existing {
		existingSet[strings.ToLower(role)] = true
	}

	addedSet := make(map[string]bool, len(desired))
	difference := make([]string, 0, len(desired))

	for _, role := range desired {
		lcRole := strings.ToLower(role)
		if existingSet[lcRole] || addedSet[lcRole] {
			continue
		}

		addedSet[lcRole] = true
		difference = append(difference, lcRole)
	}

	return difference
}
