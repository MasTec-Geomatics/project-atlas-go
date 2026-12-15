// Package inspection coordinates read-only checks of unpublished source drafts.
package inspection

import (
	"context"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

type Request struct {
	State      string
	ProviderID int64
	Config     registry.Config
}

type Layer struct {
	Name   string   `json:"name"`
	Fields []string `json:"fields"`
}

type Result struct {
	Format string  `json:"format"`
	Layers []Layer `json:"layers"`
}

// Progress reports cumulative bytes. Negative values indicate unknown counts.
type (
	Progress func(stage string, done, total int64)
	Inspect  func(context.Context, Request, Progress) (Result, error)
)
