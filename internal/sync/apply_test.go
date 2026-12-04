package sync

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestApplyHandlesAllOperationKinds(t *testing.T) {
	zauSrv, requests := newFakeZau(t, emptyZauJSON, http.StatusOK, `[]`, http.StatusOK)
	defer zauSrv.Close()

	_, zauClient := newClients(t, zauSrv.URL, zauSrv.URL)

	ops := []Operation{
		{Kind: OpUpdateCore, CID: 1000001, VUser: vController(1000001, "home", nil, "ZAU")},
		{Kind: OpUpdateMembership, CID: 1000002, VUser: vController(1000002, "home", nil, "ZAU")},
		{Kind: OpUpdateVisit, CID: 1000003, VUser: vController(1000003, "visit", nil, "ZAU")},
		{Kind: OpUpdateRating, CID: 1000004, VUser: vController(1000004, "home", nil, "ZAU")},
		{Kind: OpUpdateRoles, CID: 1000005, Roles: []string{roleATM}},
		{Kind: OpRemoveMember, CID: 1000006},
		{Kind: OpRemoveCerts, CID: 1000007},
	}

	result := apply(context.Background(), zauClient, ops, fixedNow)

	want := Result{
		UpdatedCore:   1,
		MadeMember:    1,
		MadeVisitor:   1,
		UpdatedRating: 1,
		UpdatedRoles:  1,
		RemovedMember: 1,
		CertsRemoved:  1,
	}

	if result != want {
		t.Errorf("expected result %+v, got %+v", want, result)
	}

	wantRequests := []request{
		{method: http.MethodPatch, path: "/controller/1000001"},
		{method: http.MethodPatch, path: "/controller/1000002/member"},
		{method: http.MethodPatch, path: "/controller/1000003/visit"},
		{method: http.MethodPatch, path: "/controller/1000004/rating"},
		{method: http.MethodPut, path: "/controller/1000005/roles"},
		{method: http.MethodPatch, path: "/controller/1000006/member"},
		{method: http.MethodPatch, path: "/controller/1000007/remove-cert"},
	}

	if len(*requests) != len(wantRequests) {
		t.Fatalf("expected %d write requests, got %d: %+v", len(wantRequests), len(*requests), *requests)
	}

	for i, wantReq := range wantRequests {
		gotReq := (*requests)[i]

		if gotReq.method != wantReq.method || gotReq.path != wantReq.path {
			t.Errorf("request %d: expected %s %s, got %s %s",
				i, wantReq.method, wantReq.path, gotReq.method, gotReq.path)
		}
	}
}

func TestApplyDoesNotCountFailedWrites(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	_, zauClient := newClients(t, server.URL, server.URL)

	ops := []Operation{
		{Kind: OpUpdateCore, CID: 1000001, VUser: vController(1000001, "home", nil, "ZAU")},
		{Kind: OpUpdateRating, CID: 1000002, VUser: vController(1000002, "home", nil, "ZAU")},
	}

	result := apply(context.Background(), zauClient, ops, fixedNow)

	if result != (Result{}) {
		t.Errorf("expected empty result on failed writes, got %+v", result)
	}
}

func TestApplyTracksOpCreate(t *testing.T) {
	zauSrv, requests := newFakeZau(t, emptyZauJSON, http.StatusOK, `[]`, http.StatusOK)
	defer zauSrv.Close()

	_, zauClient := newClients(t, zauSrv.URL, zauSrv.URL)

	ops := []Operation{
		{Kind: OpCreate, CID: 1000001, VUser: vController(1000001, "home", nil, "ZAU")},
	}

	result := apply(context.Background(), zauClient, ops, fixedNow)

	if result.Added != 1 {
		t.Errorf("expected 1 added, got %d", result.Added)
	}

	if got := findRequest(requests, http.MethodPost, "/controller/1000001"); got == nil {
		t.Errorf("expected POST /controller/1000001, requests: %+v", *requests)
	}
}

func TestApplyLogsUnknownOperationKind(t *testing.T) {
	zauSrv, requests := newFakeZau(t, emptyZauJSON, http.StatusOK, `[]`, http.StatusOK)
	defer zauSrv.Close()

	_, zauClient := newClients(t, zauSrv.URL, zauSrv.URL)

	ops := []Operation{{Kind: OperationKind(99), CID: 1000001}}

	result := apply(context.Background(), zauClient, ops, fixedNow)

	if result != (Result{}) {
		t.Errorf("expected empty result for unknown op, got %+v", result)
	}

	if len(*requests) != 0 {
		t.Errorf("expected no requests for unknown op, got %+v", *requests)
	}
}

func TestOperationKindString(t *testing.T) {
	tests := map[OperationKind]string{
		OpCreate:           "create",
		OpUpdateCore:       "update-core",
		OpUpdateMembership: "update-membership",
		OpUpdateVisit:      "update-visit",
		OpUpdateRating:     "update-rating",
		OpUpdateRoles:      "update-roles",
		OpRemoveMember:     "remove-member",
		OpRemoveCerts:      "remove-certs",
		OperationKind(99):  "unknown",
	}

	for kind, want := range tests {
		if got := kind.String(); got != want {
			t.Errorf("OperationKind(%d).String() = %q, want %q", kind, got, want)
		}
	}
}

func TestAddNewRolesDeduplicates(t *testing.T) {
	got := addNewRoles([]string{roleATM, vatusaRoleATM}, []string{roleEC, vatusaRoleATM})

	want := []string{roleATM, roleEC}

	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}
}

func applyRecorder(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()

	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()

	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))

	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
	})

	return recorder
}

func applyLogCapture(t *testing.T) *bytes.Buffer {
	t.Helper()

	var logs bytes.Buffer

	previous := slog.Default()

	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))

	t.Cleanup(func() {
		slog.SetDefault(previous)
	})

	return &logs
}

func applyOperationSpan(t *testing.T, recorder *tracetest.SpanRecorder) tracetest.SpanStub {
	t.Helper()

	for _, span := range tracetest.SpanStubsFromReadOnlySpans(recorder.Ended()) {
		if span.Name == "sync.apply_operation" {
			return span
		}
	}

	t.Fatal("no apply operation span recorded")

	return tracetest.SpanStub{}
}

func hasAttribute(span tracetest.SpanStub, want attribute.KeyValue) bool {
	return slices.Contains(span.Attributes, want)
}

func TestApplyStartsOperationSpanAndLogsOutcome(t *testing.T) {
	recorder := applyRecorder(t)
	logs := applyLogCapture(t)

	zauSrv, _ := newFakeZau(t, emptyZauJSON, http.StatusOK, `[]`, http.StatusOK)
	defer zauSrv.Close()

	_, zauClient := newClients(t, zauSrv.URL, zauSrv.URL)

	ops := []Operation{{Kind: OpUpdateRating, CID: 1000001, VUser: vController(1000001, "home", nil, "ZAU")}}

	result := apply(context.Background(), zauClient, ops, fixedNow)
	if result.UpdatedRating != 1 {
		t.Fatalf("expected 1 rating update, got %+v", result)
	}

	span := applyOperationSpan(t, recorder)
	for _, want := range []attribute.KeyValue{
		attribute.String("sync.op", "update-rating"),
		attribute.Int("controller.cid", 1000001),
		attribute.Int("sync.index", 1),
		attribute.Int("sync.total", 1),
	} {
		if !hasAttribute(span, want) {
			t.Errorf("operation span missing %v", want)
		}
	}

	if span.Status.Code != codes.Ok {
		t.Errorf("span status = %v, want Ok", span.Status.Code)
	}

	got := logs.String()
	for _, want := range []string{
		`msg="applied operation"`,
		"op=update-rating",
		"cid=1000001",
		"from=0",
		"to=3",
		"index=1",
		"total=1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log output %q missing %q", got, want)
		}
	}

	if strings.Contains(got, "setting rating") {
		t.Errorf("log output %q still has pre-call client log", got)
	}
}

func TestApplyLogsOperationDetails(t *testing.T) {
	zauSrv, _ := newFakeZau(t, emptyZauJSON, http.StatusOK, `[]`, http.StatusOK)
	defer zauSrv.Close()

	_, zauClient := newClients(t, zauSrv.URL, zauSrv.URL)
	logs := applyLogCapture(t)

	vUser := vController(1000001, "home", nil, "ZAU")
	vUser.FName = "New"

	zUser := zUser(1000001, true, false, []string{"atm", "et"})
	zUser.FName = "Old"
	zUser.Rating = 1
	zUser.CertCodes = []string{"c1", "c2"}

	ops := []Operation{
		{Kind: OpUpdateCore, CID: 1000001, VUser: vUser, ZUser: zUser},
		{Kind: OpUpdateRating, CID: 1000001, VUser: vUser, ZUser: zUser},
		{Kind: OpUpdateRoles, CID: 1000001, ZUser: zUser, Roles: []string{"atm", "ec"}},
		{Kind: OpRemoveCerts, CID: 1000001, ZUser: zUser},
	}

	apply(context.Background(), zauClient, ops, fixedNow)

	got := logs.String()
	for _, want := range []string{
		"changed=[fname]",
		"from=1",
		"to=3",
		"added=[ec]",
		`certs="[c1 c2]"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log output %q missing %q", got, want)
		}
	}

	for _, unwanted := range []string{"name=", "removed="} {
		if strings.Contains(got, unwanted) {
			t.Errorf("log output %q should not contain %q", got, unwanted)
		}
	}
}

func TestApplyLogsFailedOperationOnce(t *testing.T) {
	recorder := applyRecorder(t)
	logs := applyLogCapture(t)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	_, zauClient := newClients(t, server.URL, server.URL)

	ops := []Operation{{Kind: OpUpdateRating, CID: 1000001, VUser: vController(1000001, "home", nil, "ZAU")}}

	apply(context.Background(), zauClient, ops, fixedNow)

	span := applyOperationSpan(t, recorder)
	if span.Status.Code != codes.Error {
		t.Errorf("span status = %v, want Error", span.Status.Code)
	}

	got := logs.String()
	if strings.Count(got, "level=ERROR") != 1 {
		t.Errorf("expected one error log, got %q", got)
	}

	for _, want := range []string{`msg="failed to apply operation"`, "op=update-rating", "cid=1000001"} {
		if !strings.Contains(got, want) {
			t.Errorf("log output %q missing %q", got, want)
		}
	}

	if strings.Contains(got, "request failed with non-success status") {
		t.Errorf("log output %q still has duplicate client error log", got)
	}
}
