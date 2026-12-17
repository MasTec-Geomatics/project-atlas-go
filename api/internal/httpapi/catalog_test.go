package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/inspection"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/monitor"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry/registrydb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/telemetry"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	writeDeadline  time.Time
	boundedWrites  int
	rejectDeadline bool
}

func (w *deadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	if w.rejectDeadline {
		return http.ErrNotSupported
	}
	w.writeDeadline = deadline
	return nil
}

func (w *deadlineRecorder) Write(data []byte) (int, error) {
	if !w.writeDeadline.IsZero() {
		w.boundedWrites++
	}
	return w.ResponseRecorder.Write(data)
}

func TestCatalogAuthorizationAndCompatibility(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6",
		postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := container.Terminate(ctx); err != nil {
			t.Error(err)
		}
	})
	atlasURL, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	atlas, err := pgxpool.New(ctx, atlasURL)
	if err != nil {
		t.Fatal(err)
	}
	defer atlas.Close()
	if _, err := atlas.Exec(ctx, "CREATE DATABASE reference"); err != nil {
		t.Fatal(err)
	}
	referenceURL, err := url.Parse(atlasURL)
	if err != nil {
		t.Fatal(err)
	}
	referenceURL.Path = "/reference"
	for destination, dsn := range map[string]string{"atlas": atlasURL, "reference": referenceURL.String()} {
		if err := migrations.Up(ctx, destination, dsn); err != nil {
			t.Fatal(err)
		}
	}
	reference, err := pgxpool.New(ctx, referenceURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer reference.Close()
	_, err = registry.NewStore(reference).ImportLegacy(ctx, "fixture", []registry.LegacySource{
		{ID: 301, Layer: "boundaries.counties", URL: "https://data.example.org/counties", AccessType: "file", Format: "GPKG", Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	const issuer = "https://atlas-fixture.clerk.accounts.dev"
	const origin = "https://atlas.example.org"
	if _, err := atlas.Exec(ctx, "INSERT INTO atlas_auth.reference_roles (issuer, subject, role, granted_by) VALUES ($1, 'cutoff', 'viewer', 'fixture'), ($1, 'unlinked', 'admin', 'fixture'), ($1, 'inactive', 'maintainer', 'fixture'), ($1, 'retired', 'viewer', 'fixture'), ($1, 'viewer', 'viewer', 'fixture'), ($1, 'operator', 'operator', 'fixture'), ($1, 'maintainer', 'maintainer', 'fixture')", issuer); err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyBytes, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	seedEmployees(t, atlas, issuer)
	const audience = "atlas-api"
	verifier, err := identity.NewClerk(issuer, origin, audience, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: keyBytes}))
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	token := func(actor string) string {
		t.Helper()
		token, err := jwt.Signed(signer).Claims(jwt.Claims{
			Issuer: issuer, Subject: actor, Audience: jwt.Audience{audience}, Expiry: jwt.NewNumericDate(time.Now().Add(10 * time.Minute)),
		}).Claims(map[string]any{"azp": origin, "sid": "fixture", "role": "admin"}).Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	pools := iamRuntimePools(t, atlas, reference, atlasURL)
	policy := pools.Atlas
	auth := identity.NewAuthorizer(verifier, policy)
	checks, err := monitor.New(pools.Reference)
	if err != nil {
		t.Fatal(err)
	}
	store := registry.NewStore(pools.Reference)
	queue, err := execution.New(pools.Reference)
	if err != nil {
		t.Fatal(err)
	}
	instrument, err := telemetry.HTTP(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	handler := New("test", nil, CatalogAccess{
		Reader: registrydb.New(pools.Reference), Authorizer: auth,
		Loads:   LoadAccess{Queries: executiondb.New(pools.Reference), Queue: queue},
		Sources: SourceAccess{Index: registrydb.New(pools.Reference), Store: &store},
		Checks:  checks,
	}, instrument)
	viewer := "Bearer " + token("viewer")
	t.Run("permission matrix", func(t *testing.T) {
		checkReferenceMatrix(t, atlas, auth, "Bearer "+token("matrix"))
	})
	checkIdentityBoundary(t, atlas, catalogFixture{policy: policy, reader: registrydb.New(pools.Reference), handler: handler, viewer: viewer}, issuer)
	for _, actor := range []string{"unlinked", "inactive", "retired"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/reference/layers", nil).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer "+token(actor))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("legacy grant alone authorized %s: %d", actor, rec.Code)
		}
	}
	for _, tc := range []struct {
		path, auth string
		code       int
	}{
		{"/api/v1/reference/sources", "", 401},
		{"/api/v1/reference/layers", "Bearer " + token("outside"), 403},
		{"/api/v1/reference/layers", viewer, 200},
		{"/api/v1/reference/sources", viewer, 200},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil).WithContext(ctx)
		req.Header.Set("Authorization", tc.auth)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		if recorder.Code != tc.code {
			t.Fatalf("%s: expected %d, got %d %s", tc.path, tc.code, recorder.Code, recorder.Body)
		}
		switch {
		case tc.code == 401 && recorder.Header().Get("WWW-Authenticate") != "Bearer":
			t.Fatal("unauthenticated response did not advertise bearer authentication")
		case tc.code == 200 && strings.HasSuffix(tc.path, "/layers"):
			var layers []LayerRead
			err := json.Unmarshal(recorder.Body.Bytes(), &layers)
			if err != nil || len(layers) != 1 || !layers[0].HasFederalSource || layers[0].Title != "counties" || layers[0].Group != "boundaries" {
				t.Fatalf("unexpected layer response: %s %v", recorder.Body, err)
			}
		case tc.code == 200:
			var sources []SourceRead
			err := json.Unmarshal(recorder.Body.Bytes(), &sources)
			if err != nil || len(sources) != 1 || sources[0].RevisionId < 1 || sources[0].Id != 301 || sources[0].State != nil ||
				sources[0].AccessType != "file" || sources[0].Format != "GPKG" || !sources[0].IsEnabled || !sources[0].ClipToState {
				t.Fatalf("unexpected source response: %s %v", recorder.Body, err)
			}
		}
	}
	if _, err := auth.Check(ctx, viewer, identity.SubmitLoads); err != identity.ErrForbidden {
		t.Fatalf("viewer acquired mutation privileges: %v", err)
	}

	batch := `[{"layer":"boundaries.counties","state":"TX"},{"layer":"boundaries.counties","state":"TX"}]`
	request := func(method, path, bearer, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		req.Header.Set("Authorization", bearer)
		response := httptest.NewRecorder()
		recorder := &deadlineRecorder{ResponseRecorder: response}
		handler.ServeHTTP(recorder, req)
		if method == http.MethodPost && path == "/api/v1/reference/sources/checks" && (recorder.boundedWrites != 2 || !recorder.writeDeadline.IsZero()) {
			t.Fatalf("expected deadlines for progress and completion, got %d", recorder.boundedWrites)
		}
		if response.Code != status {
			t.Fatalf("%s %s: wanted %d, got %d %s", method, path, status, response.Code, response.Body)
		}
		return response
	}
	var createdIdentities int
	if err := atlas.QueryRow(ctx, "SELECT count(*) FROM atlas_auth.external_identities WHERE subject IN ('outside','unlinked')").Scan(&createdIdentities); err != nil || createdIdentities != 0 {
		t.Fatalf("sign-in created %d links: %v", createdIdentities, err)
	}
	request(http.MethodPost, "/api/v1/reference/loads/bad/cancel", viewer, "", 400)
	request(http.MethodPatch, "/api/v1/reference/sources/bad", viewer, "", 400)
	operator := "Bearer " + token("operator")
	request(http.MethodPost, "/api/v1/reference/loads", viewer, batch, 403)
	const loadsPath = "/api/v1/reference/loads"
	for _, invalid := range []string{"[]", "null", "{", batch + "null", `[{"layer":"boundaries.counties","state":"TX","federal_only":null}]`, `[{"layer":"boundaries.counties","state":"TX","expected_publication_id":null}]`, `[{"layer":"boundaries.counties","state":"tx"}]`} {
		request(http.MethodPost, loadsPath, operator, invalid, 422)
	}
	const mixed = `[
		{"layer":"boundaries.counties","state":"TX"},
		{"layer":"boundaries.counties","state":"TX","federal_only":true},
		{"layer":"boundaries.counties","state":"AL","federal_only":null}
	]`
	rejected := request(http.MethodPost, loadsPath, operator, mixed, 422)
	var problems struct{ Detail []string }
	if err := json.Unmarshal(rejected.Body.Bytes(), &problems); err != nil || len(problems.Detail) != 1 || !strings.HasPrefix(problems.Detail[0], "Invalid load at position 3.") {
		t.Fatalf("expected only the invalid entry before conflict checks: %s", rejected.Body)
	}
	checkRevokedValidation := func(t *testing.T) {
		q := revokeDuringValidation{LoadQueries: executiondb.New(pools.Reference), revoke: func() { revokeOperator(t, atlas) }}
		h := New("test", nil, CatalogAccess{Authorizer: auth, Loads: LoadAccess{Queries: q, Queue: queue}})
		req := httptest.NewRequest(http.MethodPost, loadsPath, strings.NewReader(batch)).WithContext(t.Context())
		req.Header.Set("Authorization", operator)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		restoreOperator(t, atlas)
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "boundaries.counties") {
			t.Errorf("revoked during validation: %d %s", w.Code, w.Body)
		}
	}
	t.Run("revoke during valid load validation", checkRevokedValidation)
	started := request(http.MethodPost, "/api/v1/reference/loads", operator, batch, 202)
	t.Run("revoke during busy load validation", checkRevokedValidation)
	assertActor(t, atlas, reference, "operator", "SELECT requested_by FROM atlas_etl.executions")
	if body := strings.TrimSpace(started.Body.String()); body != `{"loads":[{"federal_only":false,"layer":"boundaries.counties","state":"TX"}]}` {
		t.Fatalf("unexpected submitted batch: %s", body)
	}
	request(http.MethodPost, "/api/v1/reference/loads", operator, batch, 422)
	recent := request(http.MethodGet, "/api/v1/reference/loads", viewer, "", 200)
	var runs []LoadRead
	if err := json.Unmarshal(recent.Body.Bytes(), &runs); err != nil || len(runs) != 1 || runs[0].Status != "queued" {
		t.Fatalf("unexpected recent loads: %s %v", recent.Body, err)
	}
	cancelPath := fmt.Sprintf("/api/v1/reference/loads/%d/cancel", runs[0].Id)
	request(http.MethodPost, cancelPath, viewer, "", 403)
	request(http.MethodPost, loadsPath+"/999999/cancel", operator, "", 404)
	canceled := request(http.MethodPost, cancelPath, operator, "", 202)
	request(http.MethodPost, cancelPath, operator, "", 409)
	if strings.TrimSpace(canceled.Body.String()) != "null" {
		t.Fatalf("cancel response differs from baseline: %s", canceled.Body)
	}

	maintainer := "Bearer " + token("maintainer")
	const checkPath = "/api/v1/reference/sources/check"
	const draft = `{"layer":"soils.fixture","state":"TX","download_url":"https://data.example.org/inventory"}`
	request(http.MethodPost, checkPath, operator, draft, 403)
	request(http.MethodPost, checkPath, maintainer, strings.Replace(draft, "}", `,"access_type":"share"}`, 1), 422)
	for _, invalid := range []string{"{", strings.Replace(draft, "TX", "XX", 1), strings.Replace(draft, "soils.fixture", "invalid", 1), strings.Replace(draft, "https:", "http:", 1), strings.Replace(draft, "data.example.org", "unregistered.invalid", 1), strings.Replace(draft, "inventory", "inventory?token=private", 1)} {
		request(http.MethodPost, checkPath, maintainer, invalid, 422)
	}
	payload := `{"layer":"soils.fixture","state":"TX","download_url":"https://data.example.org/inventory","access_type":"file","format":"GPKG","license":"fixture","is_enabled":false}`
	request(http.MethodPost, "/api/v1/reference/sources", operator, payload, 403)
	t.Run("denial during request body", func(t *testing.T) {
		checkWriteRevocation(t, atlas, handler, maintainer, http.MethodPost, loadsPath, `[{"layer":"missing.layer","state":"TX"}]`)
		checkWriteRevocation(t, atlas, handler, maintainer, http.MethodPost, "/api/v1/reference/sources", payload)
	})
	added := request(http.MethodPost, "/api/v1/reference/sources", maintainer, payload, 201)
	var created SourceRead
	if err := json.Unmarshal(added.Body.Bytes(), &created); err != nil || created.RevisionId < 1 || created.Id == 301 ||
		created.IsEnabled || created.License == nil || *created.License != "fixture" {
		t.Fatalf("unexpected inserted source: %s %v", added.Body, err)
	}
	assertActor(t, atlas, reference, "maintainer", "SELECT revision_author FROM atlas_etl.source_revisions ORDER BY id DESC LIMIT 1")
	checkStateCoverage := func(want string) {
		t.Helper()
		reply := request(http.MethodGet, "/api/v1/reference/layers", viewer, "", 200)
		var layers []LayerRead
		if err := json.Unmarshal(reply.Body.Bytes(), &layers); err != nil || len(layers) != 2 || layers[1].HasFederalSource || layers[1].StateCodes == nil || strings.Join(*layers[1].StateCodes, ",") != want {
			t.Fatalf("unexpected enabled state coverage: %s %v", reply.Body, err)
		}
	}
	checkStateCoverage("")
	t.Run("ordered problems and atomic batch", func(t *testing.T) {
		rejected := request(http.MethodPost, loadsPath, operator, `[
 {"layer":"boundaries.counties","state":"AL"},
 {"layer":"soils.fixture","state":"TX"},
 {"layer":"not a layer","state":"TX"},
 {"layer":"soils.fixture","state":"OK","federal_only":true},
 {"layer":"boundaries.counties","state":"AL","federal_only":true},
 {"layer":"boundaries.counties","state":"AL","federal_only":true}
 ]`, 422)
		want := `{"detail":["boundaries.counties in AL is asked for both with and without federal_only","No enabled source for soils.fixture in TX","No layer named 'not a layer'","No enabled federal source for soils.fixture in OK"]}`
		if strings.TrimSpace(rejected.Body.String()) != want {
			t.Fatalf("unexpected rejection %s", rejected.Body)
		}
		recent := request(http.MethodGet, loadsPath, viewer, "", 200)
		if strings.Contains(recent.Body.String(), `"status":"queued"`) {
			t.Fatal("partially accepted invalid batch")
		}
	})
	sourcePath := fmt.Sprintf("/api/v1/reference/sources/%d", created.Id)
	for _, invalid := range []string{`{"revision_id":null}`, `{"revision_id":0}`, `{"revision_id":"1"}`} {
		request(http.MethodPatch, sourcePath, maintainer, invalid, 422)
	}
	request(http.MethodPatch, sourcePath, operator, `{"is_heavy":true}`, 403)
	updated := request(http.MethodPatch, sourcePath, maintainer,
		fmt.Sprintf(`{"revision_id":%d,"license":null,"is_enabled":true,"is_heavy":true}`, created.RevisionId), 200)
	var patched SourceRead
	if err := json.Unmarshal(updated.Body.Bytes(), &patched); err != nil || patched.Id != created.Id ||
		patched.RevisionId <= created.RevisionId || !patched.IsHeavy || !patched.IsEnabled || patched.License != nil || patched.DownloadUrl != created.DownloadUrl {
		t.Fatalf("unexpected source patch: %s %v", updated.Body, err)
	}

	checkStateCoverage("TX")
	stalePatch := fmt.Sprintf(`{"revision_id":%d,"license":"fixture","is_enabled":false}`, created.RevisionId)
	const missingPath = "/api/v1/reference/sources/9999999"
	for _, path := range []string{sourcePath, missingPath} {
		t.Run("revoke before PATCH lookup "+path, func(t *testing.T) {
			checkWriteRevocation(t, atlas, handler, maintainer, http.MethodPatch, path, stalePatch)
		})
	}
	request(http.MethodPatch, missingPath, maintainer, stalePatch, 404)
	request(http.MethodPatch, sourcePath, maintainer,
		fmt.Sprintf(`{"revision_id":%d,"license":"fixture","is_enabled":false}`, created.RevisionId), 409)
	list := request(http.MethodGet, "/api/v1/reference/sources", viewer, "", 200)
	var sources []SourceRead
	if err := json.Unmarshal(list.Body.Bytes(), &sources); err != nil || len(sources) != 2 ||
		sources[1].Id != created.Id || sources[1].RevisionId != patched.RevisionId || !sources[1].IsEnabled || sources[1].License != nil {
		t.Fatalf("stale patch changed source: %s %v", list.Body, err)
	}

	legacy := request(http.MethodPatch, sourcePath, maintainer, `{"license":"legacy"}`, 200)
	var partial SourceRead
	if err := json.Unmarshal(legacy.Body.Bytes(), &partial); err != nil || partial.License == nil ||
		*partial.License != "legacy" || !partial.IsEnabled || partial.RevisionId <= patched.RevisionId {
		t.Fatalf("legacy partial update failed: %s %v", legacy.Body, err)
	}

	// Simulate a second write before the first handler serializes its result.
	recorder := httptest.NewRecorder()
	active, err := registrydb.New(pools.Reference).ActiveSource(ctx, created.Id)
	if err != nil {
		t.Fatal(err)
	}
	history, err := store.History(ctx, active.ID)
	if err != nil || len(history) != 3 {
		t.Fatalf("unexpected revisions: %v %v", history, err)
	}
	for _, revision := range history {
		if revision.ID == created.RevisionId {
			respondSource(recorder, created.Id, created.Layer, revision, http.StatusCreated)
		}
	}
	var first SourceRead
	if err := json.Unmarshal(recorder.Body.Bytes(), &first); err != nil || first.RevisionId != created.RevisionId || first.IsEnabled {
		t.Fatalf("create response changed after a later save: %s", recorder.Body)
	}

	if _, err := reference.Exec(ctx, `
		WITH installed AS (
			INSERT INTO atlas_etl.executions (dataset_id,state,requested_by,configuration_snapshot,status,finished_at)
			SELECT 1,'TX','fixture',configuration_snapshot,'succeeded',now()
			FROM atlas_etl.executions WHERE id=$1 RETURNING id
		)
		INSERT INTO atlas_etl.publications (execution_id,dataset_id,state,row_count)
		SELECT id,1,'TX',1 FROM installed
	`, runs[0].Id); err != nil {
		t.Fatal(err)
	}
	batchID, err := checks.Submit(ctx, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	queued, err := checks.Status(ctx, batchID)
	if err != nil || queued.Total != 1 || queued.Status != "queued" {
		t.Fatalf("incorrect pinned total: %+v %v", queued, err)
	}
	stream := server{catalog: CatalogAccess{Authorizer: auth, Checks: checks}}
	t.Run("inspection deadline", func(t *testing.T) {
		actor, err := auth.Check(t.Context(), maintainer, identity.InspectSources)
		if err != nil {
			t.Fatal(err)
		}
		expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		req := httptest.NewRequest(http.MethodPost, checkPath, nil).WithContext(t.Context())
		w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		if stream.streamInspection(expired, w, req, 0, actor) || !strings.Contains(w.Body.String(), "timed out") {
			t.Fatalf("missing final timeout event: %s", w.Body)
		}
	})
	streamRequest := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	streamRequest.Header.Set("Authorization", operator)
	streamActor, err := auth.Check(ctx, operator, identity.CheckSources)
	if err != nil {
		t.Fatal(err)
	}
	waiting := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	stream.streamChecks(waiting, streamRequest, streamActor, batchID, time.Millisecond)
	if !strings.Contains(waiting.Body.String(), "queued") {
		t.Fatalf("no queued notice: %s", waiting.Body)
	}
	if waiting.boundedWrites != 1 || !waiting.writeDeadline.IsZero() {
		t.Fatal("queued notification needs its own write deadline")
	}
	blocked := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder(), rejectDeadline: true}
	stream.streamChecks(blocked, streamRequest, streamActor, batchID, time.Millisecond)
	if blocked.Body.Len() != 0 {
		t.Fatal("attempted an unbounded stream write")
	}
	// IAM-4-R03. Revoke after enqueue and before the worker even starts.
	request(http.MethodPost, loadsPath, operator, `[{"layer":"boundaries.counties","state":"OK"}]`, 202)
	revokeOperator(t, atlas)
	request(http.MethodPost, loadsPath, operator, batch, 403)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	permit := func(int64, time.Duration) acquisition.Permit {
		return func(context.Context) (func(time.Duration) error, error) {
			return func(time.Duration) error { return nil }, nil
		}
	}
	stopped := make(chan struct{})
	inspect := func(ctx context.Context, req inspection.Request, progress inspection.Progress) (inspection.Result, error) {
		if req.Config.Endpoint == "https://data.example.org/full" {
			return inspection.Result{}, fmt.Errorf("private directory /tmp/sensitive: %w", syscall.ENOSPC)
		}
		if req.Config.Endpoint == "https://data.example.org/slow" {
			progress("downloading", 0, -1)
			select {
			case <-ctx.Done():
				close(stopped)
			case <-time.After(8 * time.Second):
			}
			return inspection.Result{}, fmt.Errorf("interrupted")
		}
		if _, ok := ctx.Deadline(); !ok || req.State != "TX" || req.ProviderID < 1 || req.Config.Format != "" || req.Config.Endpoint != "https://data.example.org/inventory" {
			return inspection.Result{}, fmt.Errorf("sensitive provider response")
		}
		progress("downloading", 10, 10)
		progress("unzipping", 20, 20)
		progress("reading", -1, -1)
		return inspection.Result{Format: "GPKG", Layers: []inspection.Layer{{Name: "roads", Fields: []string{"name"}}}}, nil
	}
	workerChecks, err := monitor.New(reference)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := execution.NewWorker(reference, logger, time.Minute, execution.LoadLimits{Total: 1, Heavy: 1, PerHost: 3},
		func(context.Context, execution.Run) (execution.Publish, error) {
			return func(context.Context, pgx.Tx) error { return nil }, nil
		}, workerChecks.Register(acquisition.Policy{}, permit, logger), workerChecks.RegisterInspection(inspect))
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stop, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := worker.Stop(stop); err != nil {
			t.Error(err)
		}
	}()
	t.Run("service authority survives revocation", func(t *testing.T) {
		checkQueuedLoad(t, atlas, reference)
	})
	catalogCounts := func() [3]int64 {
		t.Helper()
		var counts [3]int64
		err := reference.QueryRow(ctx, `SELECT (SELECT count(*) FROM atlas_etl.sources), (SELECT count(*) FROM atlas_etl.source_revisions), (SELECT count(*) FROM atlas_etl.publications)`).Scan(&counts[0], &counts[1], &counts[2])
		if err != nil {
			t.Fatal(err)
		}
		return counts
	}
	before := catalogCounts()
	interrupted := httptest.NewRequest(http.MethodPost, checkPath, strings.NewReader(strings.Replace(draft, "inventory", "slow", 1))).WithContext(ctx)
	interrupted.Header.Set("Authorization", maintainer)
	handler.ServeHTTP(&deadlineRecorder{ResponseRecorder: httptest.NewRecorder(), rejectDeadline: true}, interrupted)
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("inspection kept running after failed stream write")
	}
	t.Run("live stream authorization", func(t *testing.T) {
		checkStreamRevocation(t, atlas, checks, issuer, draft)
	})
	checked := request(http.MethodPost, checkPath, maintainer, draft, 200)
	if checked.Header().Get("Content-Type") != "application/x-ndjson" || !strings.Contains(checked.Body.String(), `"fields":["name"]`) {
		t.Fatalf("unexpected draft inspection %s", checked.Body)
	}
	steps := strings.Split(strings.TrimSpace(checked.Body.String()), "\n")
	if len(steps) != 4 {
		t.Fatalf("unexpected inspection events: %s", checked.Body)
	}
	for i, stage := range []string{"downloading", "unzipping", "reading", "done"} {
		var event monitor.InspectionEvent
		if err := json.Unmarshal([]byte(steps[i]), &event); err != nil || event.Stage != stage {
			t.Fatalf("expected %s event, got %s", stage, steps[i])
		}
		if i < 2 && (event.Done == nil || event.Total == nil || *event.Done != int64((i+1)*10) || *event.Total != *event.Done) {
			t.Fatalf("unexpected inspection progress: %s", steps[i])
		}
	}
	failed := request(http.MethodPost, checkPath, maintainer, strings.Replace(draft, "inventory", "other", 1), 200)
	if !strings.Contains(failed.Body.String(), `"stage":"failed"`) || strings.Contains(failed.Body.String(), "sensitive") {
		t.Fatalf("unsafe inspection failure %s", failed.Body)
	}
	full := request(http.MethodPost, checkPath, maintainer, strings.Replace(draft, "inventory", "full", 1), 200)
	if !strings.Contains(full.Body.String(), `"stage":"failed"`) || !strings.Contains(full.Body.String(), "storage_full") || strings.Contains(full.Body.String(), "sensitive") {
		t.Fatalf("missing safe storage guidance: %s", full.Body)
	}
	if after := catalogCounts(); after != before {
		t.Fatalf("inspection changed catalog or publications: %v -> %v", before, after)
	}
	events := request(http.MethodPost, "/api/v1/reference/sources/checks", operator, "", 200)
	if contentType := events.Header().Get("Content-Type"); contentType != "application/x-ndjson" {
		t.Fatalf("unexpected stream type %q", contentType)
	}
	lines := strings.Split(strings.TrimSpace(events.Body.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"stage":"checking"`) || !strings.Contains(lines[1], `"stage":"done"`) {
		t.Fatalf("expected check progress and completion: %s", events.Body)
	}
	summary := request(http.MethodGet, "/api/v1/reference/sources/checks", viewer, "", 200)
	var observations SourceChecksRead
	if err := json.Unmarshal(summary.Body.Bytes(), &observations); err != nil || observations.CheckedAt == nil ||
		observations.UncheckedCount != 1 || observations.CheckedCount != 0 {
		t.Fatalf("unknown version was counted as verified: %v %v", observations, err)
	}
	for _, tc := range []struct {
		state              string
		updates, unchecked int
	}{
		{"changed", 1, 0}, {"unknown", 1, 1}, {"unchanged", 0, 0}, {"unknown", 0, 1},
	} {
		_, err := reference.Exec(ctx, `WITH b AS (INSERT INTO atlas_etl.source_check_batches(requested_by,status,finished_at)
	    VALUES ('fixture','succeeded',now()) RETURNING id)
	    INSERT INTO atlas_etl.source_observations(batch_id,execution_id,availability,version_state)
	    SELECT b.id,p.execution_id,'available',$1 FROM b CROSS JOIN atlas_etl.publications p`, tc.state)
		if err != nil {
			t.Fatal(err)
		}
		got, err := checks.Summary(ctx)
		if err != nil || len(got.Updates) != tc.updates || got.Unchecked != tc.unchecked {
			t.Fatalf("after %s: %+v %v", tc.state, got, err)
		}
	}
	var prior string
	if err := reference.QueryRow(ctx, "SELECT execution_id::text FROM atlas_etl.publications").Scan(&prior); err != nil {
		t.Fatal(err)
	}
	// Only the latest publication is installed. Superseded modes retain their
	// last verified outcome even after a later inconclusive probe.
	if _, err := reference.Exec(ctx, `
		WITH federal AS (
			INSERT INTO atlas_etl.executions (dataset_id,state,federal_only,requested_by,configuration_snapshot,status,finished_at)
			SELECT 1,'TX',true,'fixture',configuration_snapshot,'succeeded',now()
			FROM atlas_etl.executions WHERE id=$1 RETURNING id
		), published AS (
			INSERT INTO atlas_etl.publications (execution_id,dataset_id,state,row_count)
			SELECT id,1,'TX',1 FROM federal RETURNING execution_id
		), batch AS (
			INSERT INTO atlas_etl.source_check_batches(requested_by,status,finished_at)
			VALUES ('fixture','succeeded',now()) RETURNING id
		)
		INSERT INTO atlas_etl.source_observations(batch_id,execution_id,availability,version_state)
		SELECT batch.id,published.execution_id,'available','changed' FROM batch CROSS JOIN published
	`, runs[0].Id); err != nil {
		t.Fatal(err)
	}
	latest := request(http.MethodGet, "/api/v1/reference/sources/checks", viewer, "", 200)
	var modes SourceChecksRead
	if err := json.Unmarshal(latest.Body.Bytes(), &modes); err != nil || modes.ModeHistory == nil || len(*modes.ModeHistory) != 2 {
		t.Fatalf("per-mode check history missing: %s %v", latest.Body, err)
	}
	statePreferred, federal := (*modes.ModeHistory)[0], (*modes.ModeHistory)[1]
	if statePreferred.FederalOnly || statePreferred.VersionState != Unchanged || statePreferred.CheckedAt.IsZero() ||
		statePreferred.Layer != "boundaries.counties" || statePreferred.State != "TX" ||
		!federal.FederalOnly || federal.VersionState != Changed || federal.LastPulled.IsZero() ||
		modes.CheckedCount != 1 || modes.UncheckedCount != 0 || len(modes.Updates) != 1 || !modes.Updates[0].FederalOnly {
		t.Fatalf("history contaminated installed summary: %s", latest.Body)
	}
	if err := workerChecks.Schedule(ctx, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := workerChecks.Schedule(ctx, time.Hour); err != nil {
		t.Fatal(err)
	}
	var scheduled int
	if err := reference.QueryRow(ctx, "SELECT count(*) FROM atlas_etl.source_check_batches WHERE requested_by='atlas:scheduled-source-check'").Scan(&scheduled); err != nil || scheduled != 1 {
		t.Fatalf("scheduling was duplicated: %d %v", scheduled, err)
	}

	stale := fmt.Sprintf(`[{"layer":"boundaries.counties","state":"TX","expected_publication_id":"%s"}]`, prior)
	result := request(http.MethodPost, "/api/v1/reference/loads", operator, stale, 422)
	if !strings.Contains(result.Body.String(), "publication changed") {
		t.Fatalf("wrong refresh error: %s", result.Body)
	}

	request(http.MethodPost, "/api/v1/reference/loads", operator, `[{"layer":"boundaries.counties","state":"TX","expected_publication_id":"0"}]`, 422)
	request(http.MethodPost, "/api/v1/reference/loads", operator, fmt.Sprintf(`[{"layer":"boundaries.counties","state":"TX","federal_only":true,"expected_publication_id":"%s"}]`, modes.Updates[0].PublicationId), 202)
	t.Run("editing a legacy federal flag preserves retrieval identity", func(t *testing.T) {
		original, err := registrydb.New(pools.Reference).ActiveSource(ctx, 301)
		if err != nil {
			t.Fatal(err)
		}
		for _, payload := range []string{`{"is_heavy":true}`, `{"clip_to_state":false}`, `{"clip_to_state":true}`} {
			reply := request(http.MethodPatch, "/api/v1/reference/sources/301", maintainer, payload, 200)
			var effective SourceRead
			if err := json.Unmarshal(reply.Body.Bytes(), &effective); err != nil || !effective.ClipToState {
				t.Fatalf("federal clipping lost: %v", err)
			}
		}
		revisions, err := store.History(ctx, original.ID)
		if err != nil || len(revisions) < 2 {
			t.Fatalf("federal revision history: %v", err)
		}
		for _, revision := range revisions {
			if revision.Fingerprint != revisions[0].Fingerprint {
				t.Fatal("metadata edit changed the retrieval fingerprint")
			}
		}
	})
	t.Run("only maintainers can preview and confirm source imports", func(t *testing.T) {
		const path = "/api/v1/reference/sources/import"
		item := strings.Replace(payload, "/inventory", "/bulk", 1)
		preview := `{"apply":false,"sources":[` + item + `]}`
		apply := strings.Replace(preview, "false", "true", 1)
		request(http.MethodPost, path, "", apply, 401)
		request(http.MethodPost, path, viewer, preview, 403)
		request(http.MethodPost, path, operator, apply, 403)
		request(http.MethodPost, path, maintainer, `{"apply":true,"sources":[]}`, 422)
		check := func(body, status string, applied bool) {
			t.Helper()
			response := request(http.MethodPost, path, maintainer, body, 200)
			var result SourceImportResult
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Applied != applied || len(result.Results) != 1 || result.Results[0] != status {
				t.Fatalf("unexpected import result %s: %v", response.Body, err)
			}
		}
		check(strings.Replace(apply, "is_enabled\":false", "is_enabled\":null", 1), "invalid", false)
		check(strings.Replace(apply, "is_enabled", "is_enabld", 1), "invalid", false)
		check(strings.Replace(apply, `"is_enabled"`, `"keep":{"CODE":["x\u0000"]},"keep":{"OTHER":["y"]},"is_enabled"`, 1), "invalid", false)
		check(preview, "new", false)
		check(apply, "new", true)
		check(apply, "unchanged", true)
		check(strings.Replace(apply, "false", "true", 1), "conflict", false)
	})
}
