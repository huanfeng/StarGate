//go:build !linux

package ra

import (
	"context"
	"errors"
)

// Run is only supported on Linux.
func (a *Advertiser) Run(ctx context.Context) error { return errors.New("仅支持 Linux") }
