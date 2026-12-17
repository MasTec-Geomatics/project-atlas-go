package dbaccess

type Change struct {
	UserID, Version    int64
	Key, Action, Group string
}
type Status struct {
	UserID, Version                                                    int64
	OperationID, Login, Desired, Group, State, Observed, ObservedGroup string
	Inherited                                                          []string
	Drift, Terminated                                                  bool
}
type Redemption struct {
	Key, Action, OperationID string
	Version                  int64
}
type Job struct {
	OperationID string
	Urgent      bool
}
