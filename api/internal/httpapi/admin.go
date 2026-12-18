package httpapi

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strconv"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/access"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/go-chi/chi/v5"
)

type adminActor struct{}

func (s server) authorizeAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if chi.RouteContext(r.Context()).RoutePattern() == "/api/v1/admin/access" {
			w.Header().Set("Cache-Control", "no-store")
			if len(r.Header.Values("Authorization")) > 1 {
				writeAuthorizationError(w, identity.ErrUnauthenticated)
				return
			}
			actor, ok := s.authorize(w, r, "manage_roles")
			if !ok {
				return
			}
			if s.catalog.Admin == nil {
				writeAuthorizationError(w, identity.ErrUnavailable)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), adminActor{}, actor))
		}
		next.ServeHTTP(w, r)
	})
}

func decimal(n int64) string { return strconv.FormatInt(n, 10) }

func (s server) GetAccessAdmin(w http.ResponseWriter, r *http.Request) {
	actor, ok := r.Context().Value(adminActor{}).(identity.Subject)
	if !ok {
		writeAuthorizationError(w, identity.ErrForbidden)
		return
	}
	d, err := access.Read(r.Context(), s.catalog.Admin, actor)
	if err != nil {
		writeAuthorizationError(w, err)
		return
	}
	result := AccessAdmin{Permissions: d.Permissions, Users: make([]AccessUser, 0, len(d.Users)), Roles: make([]AccessRole, 0, len(d.Roles))}
	byUser := make(map[int64][]AccessAssignment)
	for _, a := range d.Assignments {
		byUser[a.UserID] = append(byUser[a.UserID], AccessAssignment{RoleId: decimal(a.RoleID), AssignmentId: a.Assignment})
	}
	for _, u := range d.Users {
		result.Users = append(result.Users, AccessUser{Id: decimal(u.ID), Name: u.Name, Email: u.Email, Version: decimal(u.Version), Status: u.Status, Assignments: append([]AccessAssignment{}, byUser[u.ID]...)})
	}
	for _, role := range d.Roles {
		result.Roles = append(result.Roles, AccessRole{Id: decimal(role.ID), Version: decimal(role.Version), Name: role.Name, Permissions: role.Permissions})
	}
	writeJSON(w, http.StatusOK, result)
}

func (s server) ChangeAccessAdmin(w http.ResponseWriter, r *http.Request) {
	actor, ok := r.Context().Value(adminActor{}).(identity.Subject)
	if !ok {
		writeAuthorizationError(w, identity.ErrForbidden)
		return
	}
	var body AccessChange
	if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 64<<10), &body, json.RejectUnknownMembers(true)); err != nil {
		writeJSON(w, 400, map[string]string{"detail": access.ErrInvalid.Error()})
		return
	}
	c, err := body.command()
	if err == nil {
		err = access.Apply(r.Context(), s.catalog.Admin, actor, c)
	}
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, access.ErrInvalid):
		writeJSON(w, 400, map[string]string{"detail": access.ErrInvalid.Error()})
	case errors.Is(err, access.ErrConflict):
		writeJSON(w, 409, map[string]string{"detail": access.ErrConflict.Error()})
	default:
		writeAuthorizationError(w, err)
	}
}

func (body AccessChange) command() (access.Change, error) {
	c := access.Change{Action: string(body.Action)}
	user := body.Action == Activate || body.Action == Deactivate
	assignment := body.Action == Assign || body.Action == Revoke
	role := body.Action == EditRole || body.Action == CreateRole
	create := body.Action == CreateUser
	if !body.Action.Valid() ||
		(body.UserId != nil) != (user || assignment) ||
		(body.RoleId != nil) != (assignment || body.Action == EditRole) ||
		(body.Version != nil) != (user || assignment || body.Action == EditRole) ||
		(body.AssignmentId != nil) != (body.Action == Revoke) ||
		(body.Name != nil) != (role || create) ||
		(body.Subject != nil) != create ||
		(body.Email != nil) != create ||
		(body.Permissions != nil) != role {
		return c, access.ErrInvalid
	}
	var err error
	if c.UserID, err = parseID(body.UserId); err != nil {
		return c, err
	}
	if c.RoleID, err = parseID(body.RoleId); err != nil {
		return c, err
	}
	if c.Version, err = parseID(body.Version); err != nil {
		return c, err
	}
	if create || role {
		c.Name = *body.Name
	}
	if create {
		c.Subject, c.Email = *body.Subject, *body.Email
	}
	if role {
		c.Permissions = *body.Permissions
	}
	if body.AssignmentId != nil {
		c.Assignment = *body.AssignmentId
	}
	return c, nil
}

func parseID(value *string) (int64, error) {
	if value == nil {
		return 0, nil
	}
	n, err := strconv.ParseInt(*value, 10, 64)
	if err != nil || n <= 0 || decimal(n) != *value {
		return 0, access.ErrInvalid
	}
	return n, nil
}
