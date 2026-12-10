package fakes

import (
	"context"
	"fmt"
	"sync"

	"github.com/ariel17/oracle/backend/internal/ports"
)

// Secrets is an in-memory ports.Secrets.
type Secrets struct {
	Err error // returned by every call when set

	mu     sync.Mutex
	values map[string]string
}

var _ ports.Secrets = (*Secrets)(nil)

// NewSecrets returns an empty fake.
func NewSecrets() *Secrets { return &Secrets{values: map[string]string{}} }

// Get implements ports.Secrets.
func (s *Secrets) Get(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Err != nil {
		return "", s.Err
	}
	v, ok := s.values[key]
	if !ok {
		return "", fmt.Errorf("secret %q: %w", key, ports.ErrNotFound)
	}
	return v, nil
}

// Set implements ports.Secrets.
func (s *Secrets) Set(_ context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Err != nil {
		return s.Err
	}
	s.values[key] = value
	return nil
}

// Delete implements ports.Secrets.
func (s *Secrets) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Err != nil {
		return s.Err
	}
	delete(s.values, key)
	return nil
}
