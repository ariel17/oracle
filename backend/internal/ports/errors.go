package ports

import "errors"

// ErrNotFound is wrapped by any port when the requested record does not exist.
var ErrNotFound = errors.New("not found")
