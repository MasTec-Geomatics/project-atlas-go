package dbtarget

import "context"

type Request struct {
	EmployeeID, Generation     int64
	OperationID, Action, Group string
	Verifier                   string // transient SCRAM only, never log or persist
}
type Observation struct {
	OperationID, Stage                     string
	Login, Group                           string
	Inherited                              []string
	Enabled, Drift, Terminated, Unresolved bool
	Generation                             int64
}
type Execute func(context.Context, Request) (Observation, error)
