package fakes

import (
	"context"
	"slices"
	"sync"

	"github.com/ariel17/oracle/backend/internal/ports"
)

// Point is one recorded measurement.
type Point struct {
	Name  string
	Kind  ports.InstrumentKind
	Value float64
	Attrs []ports.Attr
}

// Metrics is an in-memory ports.Metrics. Every measurement is checked with
// ports.ValidateMeasurement; Violations lists the ones that failed, so tests
// catch metrics missing from the catalog or attributes that could leak text.
type Metrics struct {
	mu         sync.Mutex
	points     []Point
	violations []string
}

var _ ports.Metrics = (*Metrics)(nil)

// NewMetrics returns an empty fake.
func NewMetrics() *Metrics { return &Metrics{} }

// Record implements ports.Metrics.
func (m *Metrics) Record(_ context.Context, name string, value float64, attrs ...ports.Attr) {
	m.add(Point{name, ports.Histogram, value, slices.Clone(attrs)})
}

// Add implements ports.Metrics.
func (m *Metrics) Add(_ context.Context, name string, delta int64, attrs ...ports.Attr) {
	m.add(Point{name, ports.Counter, float64(delta), slices.Clone(attrs)})
}

func (m *Metrics) add(p Point) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ports.ValidateMeasurement(p.Name, p.Kind, p.Attrs); err != nil {
		m.violations = append(m.violations, err.Error())
	}
	m.points = append(m.points, p)
}

// Points returns the measurements of name whose attributes include all of
// match, in order.
func (m *Metrics) Points(name string, match ...ports.Attr) []Point {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Point
	for _, p := range m.points {
		if p.Name != name {
			continue
		}
		ok := true
		for _, a := range match {
			if !slices.Contains(p.Attrs, a) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, p)
		}
	}
	return out
}

// Sum adds the values of Points(name, match...).
func (m *Metrics) Sum(name string, match ...ports.Attr) float64 {
	var s float64
	for _, p := range m.Points(name, match...) {
		s += p.Value
	}
	return s
}

// Violations returns the measurements that failed validation.
func (m *Metrics) Violations() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.violations)
}
