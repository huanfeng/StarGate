//go:build !windows

package sysproxy

func Set(server, bypass string) error { return ErrUnsupported }
func Clear() error                    { return ErrUnsupported }
func Get() (State, error)             { return State{}, ErrUnsupported }
func Supported() bool                 { return false }
