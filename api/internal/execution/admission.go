package execution

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// LoadLimits applies to all reference load workers sharing a database.
// Workers should use the same limits. Per-host overrides use lowercase names.
type LoadLimits struct {
	Total, Heavy, PerHost int
	HostLimits            map[string]int
}

var errCapacity = errors.New("reference load capacity occupied")

// Validate rejects unusable limits before a worker starts.
func (l LoadLimits) Validate() error {
	if l.Total < 1 || l.Total > 16 || l.Heavy < 1 || l.PerHost < 1 {
		return errors.New("worker requires positive load limits and at most 16 simultaneous loads")
	}
	for host, limit := range l.HostLimits {
		parsed, err := url.Parse("https://" + host)
		if limit < 1 || host == "" || host != strings.ToLower(host) || err != nil || parsed.Hostname() != host {
			return errors.New("host limits require lowercase hostnames and positive limits")
		}
	}
	return nil
}

// admits serializes just the admission decision through the claim commit.
// Read River first, then exclude unclaimed deliveries and old workers' pending
// retries. A finished job can only free capacity while this lock is held.
func (l LoadLimits) admits(ctx context.Context, tx pgx.Tx, q *executiondb.Queries, id int64) (bool, error) {
	if pending, err := q.PendingBoundary(ctx, id); err != nil || pending {
		return false, err
	}
	if err := q.LockLoadAdmission(ctx); err != nil {
		return false, err
	}
	client := river.ClientFromContext[pgx.Tx](ctx)
	const pageSize = 100
	params := river.NewJobListParams().Kinds(LoadJob{}.Kind()).States(rivertype.JobStateRunning).First(pageSize)
	query := executiondb.AdmissionLoadsParams{Candidate: id}
	for {
		page, err := client.JobListTx(ctx, tx, params)
		if err != nil {
			return false, err
		}
		for _, job := range page.Jobs {
			query.RunningJobs = append(query.RunningJobs, job.ID)
		}
		if len(page.Jobs) < pageSize {
			break
		}
		params = params.After(page.LastCursor)
	}
	loads, err := q.AdmissionLoads(ctx, query)
	if err != nil {
		return false, err
	}
	return l.allows(id, loads)
}

func (l LoadLimits) allows(id int64, loads []executiondb.AdmissionLoadsRow) (bool, error) {
	// The candidate is included. Check only the budgets this load uses.
	if len(loads) > l.Total {
		return false, nil
	}
	var heavy int
	hostCount := make(map[string]int)
	var candidateHosts map[string]bool
	var candidateHeavy bool
	for _, load := range loads {
		hosts := make(map[string]bool)
		for _, endpoint := range load.Endpoints {
			parsed, err := url.Parse(endpoint)
			if err != nil {
				return false, errors.New("invalid load endpoint")
			}
			if host := strings.ToLower(parsed.Hostname()); host != "" && !hosts[host] {
				hosts[host] = true
				hostCount[host]++
			}
		}
		if load.Heavy {
			heavy++
		}
		if load.ID == id {
			candidateHosts, candidateHeavy = hosts, load.Heavy
		}
	}
	if candidateHosts == nil {
		return false, errors.New("missing load candidate")
	}
	if candidateHeavy && heavy > l.Heavy {
		return false, nil
	}
	for host := range candidateHosts {
		limit, ok := l.HostLimits[host]
		if !ok {
			limit = l.PerHost
		}
		if hostCount[host] > limit {
			return false, nil
		}
	}
	return true, nil
}
