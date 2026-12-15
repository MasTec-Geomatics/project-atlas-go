package pipeline

import (
	"context"
	"log/slog"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/jackc/pgx/v5/pgtype"
)

// One reporter per stage, called serially by its transfer or GDAL process.
// Bound both the write frequency and time spent waiting for a connection.
// A lost sample should never turn a successful download into a failed load.
type stageProgress struct {
	ctx         context.Context
	q           *pipelinedb.Queries
	id          int64
	logger      *slog.Logger
	last        time.Time
	operation   string
	done, total int64
	warned      bool
}

func (p *stageProgress) bytes(done, total int64)   { p.report("bytes", done, total) }
func (p *stageProgress) copying(done, total int64) { p.report("copying", done, total) }

func (p *stageProgress) report(operation string, done, total int64) {
	if p.ctx.Err() != nil {
		return
	}
	if p.operation == operation && total == p.total && done >= p.done {
		if done == p.done || (done != total && time.Since(p.last) < time.Second) {
			return
		}
	}
	p.operation, p.done, p.total = operation, done, total
	ctx, cancel := context.WithTimeout(p.ctx, time.Second)
	defer cancel()
	err := p.q.UpdateStageProgress(ctx, pipelinedb.UpdateStageProgressParams{
		ID: p.id, Operation: operation,
		ProgressDone:  pgtype.Int8{Int64: done, Valid: done >= 0},
		ProgressTotal: pgtype.Int8{Int64: total, Valid: total >= 0},
	})
	p.last = time.Now()
	if err != nil && !p.warned && p.ctx.Err() == nil {
		p.warned = true
		p.logger.WarnContext(p.ctx, "reference_progress_unavailable", "stage_id", p.id)
	}
}

// byteCounter observes the stream after a successful write, or as staging
// consumes the verified file. It never holds feature data between calls.
type byteCounter struct {
	count  int64
	report func(int64)
}

func (c *byteCounter) Write(data []byte) (int, error) {
	c.count += int64(len(data))
	c.report(c.count)
	return len(data), nil
}

func (p *stageProgress) transforming(done int64) { p.report("transforming", done, -1) }

// Staging may read ahead. Reserve completion for a successful transaction.
func (p *stageProgress) staging(size int64) *byteCounter {
	p.copying(0, 100)
	return &byteCounter{report: func(done int64) {
		if size > 0 {
			p.copying(min(99, int64(100*float64(done)/float64(size))), 100)
		}
	}}
}
