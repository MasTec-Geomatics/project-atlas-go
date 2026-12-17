package httpapi

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbaccess"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/iamhandoff"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/iamread"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/policy"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type IAMAccess struct {
	Denials  *pgxpool.Pool
	Handoff  *iamhandoff.Client
	DB       *pgxpool.Pool
	Provider lifecycle.Provider
	Verifier identity.Verifier
}

// The generated router can reject path, query and header parameters before
// calling a handler. Apply the same admission policy without echoing input.
func (s server) parameterError(w http.ResponseWriter, r *http.Request, err error) {
	if !strings.HasPrefix(chi.RouteContext(r.Context()).RoutePattern(), "/api/v1/iam/") {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, ok := s.iamActor(w, r); ok {
		invalidIAM(w)
	}
}

func (s server) iamActor(w http.ResponseWriter, r *http.Request) (identity.Subject, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if len(r.Header.Values("Authorization")) > 1 {
		r = r.Clone(r.Context())
		r.Header.Del("Authorization")
	}
	switch chi.RouteContext(r.Context()).RoutePattern() {
	case "/api/v1/iam/employees", "/api/v1/iam/employees/{id}/access":
		return s.authorize(w, r, "manage_employees")
	case "/api/v1/iam/employees/{id}/links", "/api/v1/iam/employees/{id}/enrollments":
		return s.authorize(w, r, "manage_identities")
	case "/api/v1/iam/roles", "/api/v1/iam/permissions":
		return s.authorize(w, r, "manage_roles")
	case "/api/v1/iam/database", "/api/v1/iam/employees/{id}/database":
		return s.authorize(w, r, "manage_database")
	case "/api/v1/iam/database/self", "/api/v1/iam/database/credential":
		return s.authorize(w, r, "use_application")
	case "/api/v1/iam/audit":
		return s.authorize(w, r, "review_audit")
	case "/api/v1/iam/enrollments/prove":
		if iam := s.catalog.IAM; iam != nil && iam.DB != nil {
			actor, err := iam.proof(r)
			if err != nil {
				iamResponse(w, nil, lifecycle.ProofFailure(r.Context(), iam.DB, err))
				return identity.Subject{}, false
			}
			return actor, true
		}
	}
	iamResponse(w, nil, identity.ErrUnavailable)
	return identity.Subject{}, false
}

// An intended account can prove control before it has any Atlas permissions.
// Only the lifecycle transaction may bind it to the enrollment.
func (iam *IAMAccess) proof(r *http.Request) (identity.Subject, error) {
	fields := strings.Fields(r.Header.Get("Authorization"))
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return identity.Subject{}, identity.ErrUnauthenticated
	}
	if iam.Verifier == nil {
		return identity.Subject{}, identity.ErrUnavailable
	}
	return iam.Verifier.Verify(r.Context(), fields[1])
}

func iamResponse(w http.ResponseWriter, payload any, err error) {
	switch {
	case err == nil:
		// IAM read projections retain int64 in Go. Preserve their precision on the wire.
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, payload, json.StringifyNumbers(true))
	case errors.Is(err, dbaccess.ErrInvalid), errors.Is(err, policy.ErrInvalid), errors.Is(err, lifecycle.ErrInvalid):
		invalidIAM(w)
	case errors.Is(err, dbaccess.ErrConflict), errors.Is(err, policy.ErrConflict), errors.Is(err, lifecycle.ErrConflict):
		writeJSON(w, http.StatusConflict, IAMError{Detail: "Change conflicts with current state"})
	case errors.Is(err, dbaccess.ErrDenied), errors.Is(err, policy.ErrDenied), errors.Is(err, lifecycle.ErrDenied):
		writeAuthorizationError(w, identity.ErrForbidden)
	case errors.Is(err, identity.ErrUnauthenticated), errors.Is(err, identity.ErrForbidden):
		writeAuthorizationError(w, err)
	default:
		writeJSON(w, http.StatusServiceUnavailable, IAMError{Detail: "Administration unavailable"})
	}
}

func invalidIAM(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadRequest, IAMError{Detail: "Invalid administration request"})
}

func (s server) iamRead(w http.ResponseWriter, r *http.Request, valid bool) *pgxpool.Pool {
	if _, ok := s.iamActor(w, r); !ok {
		return nil
	}
	// The generated binder uses URL.Query, which drops malformed pairs.
	if _, err := url.ParseQuery(r.URL.RawQuery); err != nil || !valid {
		invalidIAM(w)
		return nil
	}
	if s.catalog.IAM == nil || s.catalog.IAM.DB == nil {
		iamResponse(w, nil, identity.ErrUnavailable)
		return nil
	}
	return s.catalog.IAM.DB
}

// Zero represents omission internally. Supplied IDs must be canonical and positive.
func decimal(value string) (int64, bool) {
	n, err := strconv.ParseInt(value, 10, 64)
	return n, err == nil && n > 0 && value[0] >= '1' && value[0] <= '9'
}

func optionalDecimal(value string) (int64, bool) {
	if value == "" {
		return 0, true
	}
	return decimal(value)
}

func cursor(value *string) (int64, bool) {
	if value == nil {
		return 0, true
	}
	return decimal(*value)
}

func (s server) IAMListEmployees(w http.ResponseWriter, r *http.Request, params IAMListEmployeesParams) {
	after, valid := cursor(params.After)
	if db := s.iamRead(w, r, valid); db != nil {
		items, err := iamread.Employees(r.Context(), db, after)
		iamResponse(w, items, err)
	}
}

func (s server) IAMListRoles(w http.ResponseWriter, r *http.Request, params IAMListRolesParams) {
	after, valid := cursor(params.After)
	if db := s.iamRead(w, r, valid); db != nil {
		items, err := iamread.Roles(r.Context(), db, after)
		iamResponse(w, items, err)
	}
}

func (s server) IAMListAudit(w http.ResponseWriter, r *http.Request, params IAMListAuditParams) {
	before, valid := cursor(params.Before)
	if db := s.iamRead(w, r, valid); db != nil {
		items, err := iamread.Audit(r.Context(), db, before)
		iamResponse(w, items, err)
	}
}

func (s server) IAMListPermissions(w http.ResponseWriter, r *http.Request) {
	if db := s.iamRead(w, r, true); db != nil {
		items, err := iamread.Permissions(r.Context(), db)
		iamResponse(w, items, err)
	}
}

func (s server) IAMListLinks(w http.ResponseWriter, r *http.Request, rawID string) {
	id, valid := decimal(rawID)
	if db := s.iamRead(w, r, valid); db != nil {
		items, err := iamread.Links(r.Context(), db, id)
		iamResponse(w, items, err)
	}
}

func (s server) IAMListEnrollments(w http.ResponseWriter, r *http.Request, rawID string) {
	id, valid := decimal(rawID)
	if db := s.iamRead(w, r, valid); db != nil {
		items, err := iamread.Enrollments(r.Context(), db, id)
		iamResponse(w, items, err)
	}
}

func (s server) IAMGetAccess(w http.ResponseWriter, r *http.Request, rawID string) {
	id, valid := decimal(rawID)
	if db := s.iamRead(w, r, valid); db != nil {
		access, err := iamread.Effective(r.Context(), db, id)
		iamResponse(w, access, err)
	}
}

// JSON v2 rejects duplicate names, invalid UTF-8 and trailing documents.
// Reject unknown members too, including differently cased field names.
func (s server) iamCommand(w http.ResponseWriter, r *http.Request, key string, body any) (identity.Subject, bool) {
	actor, ok := s.iamActor(w, r)
	if !ok {
		return identity.Subject{}, false
	}
	if strings.TrimSpace(key) == "" || len(key) > 128 || !utf8.ValidString(key) ||
		json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 128<<10), body, json.RejectUnknownMembers(true)) != nil {
		invalidIAM(w)
		return identity.Subject{}, false
	}
	return actor, true
}

func (s server) IAMChangeEmployee(w http.ResponseWriter, r *http.Request, params IAMChangeEmployeeParams) {
	var body IAMEmployeeChange
	actor, ok := s.iamCommand(w, r, params.IdempotencyKey, &body)
	if !ok {
		return
	}
	userID, userOK := optionalDecimal(body.UserId)
	version, versionOK := optionalDecimal(body.Version)
	linkID, linkOK := optionalDecimal(body.LinkId)
	if !body.Action.Valid() || !userOK || !versionOK || !linkOK {
		invalidIAM(w)
		return
	}
	s.changeEmployee(w, r, actor, lifecycle.Change{
		Action: string(body.Action), Key: params.IdempotencyKey,
		UserID: userID, Version: version, Name: body.Name, Email: body.Email,
		Issuer: body.Issuer, Subject: body.Subject, LinkID: linkID, EnrollmentID: body.EnrollmentId,
	})
}

func (s server) IAMProveEnrollment(w http.ResponseWriter, r *http.Request, params IAMProveEnrollmentParams) {
	var body IAMEnrollmentProof
	actor, ok := s.iamCommand(w, r, params.IdempotencyKey, &body)
	if !ok {
		return
	}
	if body.EnrollmentId == "" {
		invalidIAM(w)
		return
	}
	s.changeEmployee(w, r, actor, lifecycle.Change{Action: "prove", Key: params.IdempotencyKey, EnrollmentID: body.EnrollmentId})
}

func (s server) changeEmployee(w http.ResponseWriter, r *http.Request, actor identity.Subject, change lifecycle.Change) {
	iam := s.catalog.IAM
	if iam == nil || iam.DB == nil {
		iamResponse(w, nil, identity.ErrUnavailable)
		return
	}
	result, err := lifecycle.Apply(r.Context(), iam.DB, iam.Provider, actor, change)
	iamResponse(w, IAMEmployeeResult{
		UserId: strconv.FormatInt(result.UserID, 10), Version: strconv.FormatInt(result.Version, 10), EnrollmentId: result.EnrollmentID,
		OperationId: result.OperationID, State: result.State,
	}, err)
}

func (s server) IAMChangeRole(w http.ResponseWriter, r *http.Request, params IAMChangeRoleParams) {
	var body IAMRoleChange
	actor, ok := s.iamCommand(w, r, params.IdempotencyKey, &body)
	if !ok {
		return
	}
	userID, userOK := optionalDecimal(body.UserId)
	version, versionOK := optionalDecimal(body.Version)
	roleID, roleOK := optionalDecimal(body.RoleId)
	if !body.Action.Valid() || !userOK || !versionOK || !roleOK {
		invalidIAM(w)
		return
	}
	iam := s.catalog.IAM
	if iam == nil || iam.DB == nil || iam.Denials == nil {
		iamResponse(w, nil, identity.ErrUnavailable)
		return
	}
	result, err := policy.Apply(r.Context(), iam.DB, iam.Denials, actor, policy.Change{
		Action: string(body.Action), Key: params.IdempotencyKey, RoleID: roleID, Version: version,
		Name: body.Name, Permissions: body.Permissions, UserID: userID, AssignmentID: body.AssignmentId,
	})
	iamResponse(w, IAMRoleResult{RoleId: strconv.FormatInt(result.RoleID, 10), Version: strconv.FormatInt(result.Version, 10), OperationId: result.OperationID}, err)
}
