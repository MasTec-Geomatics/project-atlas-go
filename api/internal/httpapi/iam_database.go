package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbaccess"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
)

func databaseResponse(w http.ResponseWriter, v dbaccess.Status, err error) {
	result := IAMDatabaseStatus{Current: v.Current, TerminationReceipt: v.TerminationReceipt, Verification: v.Verification, Recovery: v.Recovery, UserId: strconv.FormatInt(v.UserID, 10), OperationId: v.OperationID, Login: v.Login, Desired: v.Desired, Group: v.Group, State: v.State, Observed: v.Observed, ObservedGroup: v.ObservedGroup, Inherited: v.Inherited, Drift: v.Drift, Terminated: v.Terminated}
	if v.Version > 0 {
		result.Version = strconv.FormatInt(v.Version, 10)
	}
	iamResponse(w, result, err)
}

func (s server) IAMGetDatabase(w http.ResponseWriter, r *http.Request, rawID string) {
	id, valid := decimal(rawID)
	s.databaseRead(w, r, id, valid)
}

func (s server) IAMGetOwnDatabase(w http.ResponseWriter, r *http.Request) {
	s.databaseRead(w, r, 0, true)
}

func (s server) databaseRead(w http.ResponseWriter, r *http.Request, id int64, valid bool) {
	actor, ok := s.iamActor(w, r)
	if !ok {
		return
	}
	if !valid || r.URL.RawQuery != "" {
		invalidIAM(w)
		return
	}
	iam := s.catalog.IAM
	if iam == nil || iam.DB == nil {
		iamResponse(w, nil, identity.ErrUnavailable)
		return
	}
	result, err := dbaccess.Read(r.Context(), iam.DB, actor, id)
	databaseResponse(w, result, err)
}

func (s server) IAMChangeDatabase(w http.ResponseWriter, r *http.Request, params IAMChangeDatabaseParams) {
	var body IAMDatabaseChange
	actor, ok := s.iamCommand(w, r, params.IdempotencyKey, &body)
	if !ok {
		return
	}
	id, valid := decimal(body.UserId)
	version, current := optionalDecimal(body.Version)
	if !valid || !current || !body.Action.Valid() || (body.Action == "create") != (version == 0) {
		invalidIAM(w)
		return
	}
	iam := s.catalog.IAM
	if iam == nil || iam.DB == nil {
		iamResponse(w, nil, identity.ErrUnavailable)
		return
	}
	result, err := dbaccess.Request(r.Context(), iam.DB, actor, dbaccess.Change{UserID: id, Version: version, Key: params.IdempotencyKey, Action: string(body.Action), Group: body.Group})
	databaseResponse(w, result, err)
}

func (s server) IAMDatabaseCredential(w http.ResponseWriter, r *http.Request, params IAMDatabaseCredentialParams) {
	if r.TLS == nil {
		if _, ok := s.iamActor(w, r); ok {
			invalidIAM(w)
		}
		return
	}
	var body IAMCredentialChange
	_, ok := s.iamCommand(w, r, params.IdempotencyKey, &body)
	if !ok {
		return
	}
	version, valid := decimal(body.Version)
	if !valid || !body.Action.Valid() || body.Password == nil || strings.TrimSpace(*body.Password) == "" || (body.Action == "setup") != (body.OperationId != "") {
		invalidIAM(w)
		return
	}
	iam := s.catalog.IAM
	if iam == nil || iam.DB == nil {
		iamResponse(w, nil, identity.ErrUnavailable)
		return
	}
	result, err := iam.Handoff.Send(r.Context(), r.Header.Get("Authorization"), dbaccess.Redemption{Key: params.IdempotencyKey, Action: string(body.Action), Version: version, OperationID: body.OperationId}, *body.Password)
	databaseResponse(w, result, err)
}
