//go:build !linux && !darwin && !(windows && (amd64 || arm64))

package drive

import (
	"context"
	"errors"
)

// NewMounter returns a Mounter that says there is no drive here.
func NewMounter() Mounter { return &mounter{make: func() adapter { return noAdapter{} }} }

type noAdapter struct{}

var errNoDrive = errors.New("the drive works on Windows, macOS and Linux")

func (noAdapter) available() error                                          { return errNoDrive }
func (noAdapter) hooks() hooks                                              { return hooks{} }
func (noAdapter) flush()                                                    {}
func (noAdapter) attach(context.Context, *Drive, string, func(error)) error { return errNoDrive }
func (noAdapter) detach(context.Context, bool) error                        { return nil }
