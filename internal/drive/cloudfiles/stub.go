//go:build !windows || !(amd64 || arm64)

package cloudfiles

import "context"

// Everywhere but 64-bit Windows: the same API, reporting ErrUnsupported.

// Conn is a connection to a sync root; there is none here.
type Conn struct{}

func Connect(string, Provider, ConnectOptions) (*Conn, error) { return nil, ErrUnsupported }
func (*Conn) Close() error                                    { return nil }

func Supported() error                                              { return ErrUnsupported }
func Register(SyncRoot) error                                       { return ErrUnsupported }
func Unregister(string) error                                       { return ErrUnsupported }
func Registered(string) (bool, error)                               { return false, ErrUnsupported }
func RegisterLowLevel(SyncRoot) error                               { return ErrUnsupported }
func UnregisterLowLevel(string) error                               { return ErrUnsupported }
func CreatePlaceholder(string, Placeholder) error                   { return ErrUnsupported }
func UpdatePlaceholder(string, Placeholder, UpdateOptions) error    { return ErrUnsupported }
func SetInSync(string, bool) error                                  { return ErrUnsupported }
func SetPin(string, Pin, bool) error                                { return ErrUnsupported }
func Hydrate(string, func(State) bool) error                        { return ErrUnsupported }
func Dehydrate(string, Check) error                                 { return ErrUnsupported }
func Remove(string, Check) error                                    { return ErrUnsupported }
func Redraw(string)                                                 {}
func Takes(string) int64                                            { return 0 }
func DropProperties(string) error                                   { return ErrUnsupported }
func ReadDir(string) ([]Entry, error)                               { return nil, ErrUnsupported }
func Convert(string, []byte, bool, bool) error                      { return ErrUnsupported }
func GetState(string) (State, error)                                { return State{}, ErrUnsupported }
func PlatformVersion() (uint32, uint32, uint32, error)              { return 0, 0, 0, ErrUnsupported }
func Revert(string) error                                           { return ErrUnsupported }
func UserSID() (string, error)                                      { return "", ErrUnsupported }
func WatchTree(context.Context, string, func(), func(string)) error { return ErrUnsupported }
func FileSystem(string) (string, error)                             { return "", ErrUnsupported }
