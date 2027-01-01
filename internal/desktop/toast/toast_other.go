//go:build !windows

package toast

import "errors"

func show(_, _ string) error { return errors.ErrUnsupported }
