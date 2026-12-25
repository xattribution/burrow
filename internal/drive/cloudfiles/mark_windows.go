//go:build windows && (amd64 || arm64)

package cloudfiles

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	winrt "github.com/saltosystems/winrt-go"
	"github.com/saltosystems/winrt-go/windows/foundation"
	"golang.org/x/sys/windows"

	"burrow/internal/drive/cloudfiles/internal/winrt/foundation/collections"
	"burrow/internal/drive/cloudfiles/internal/winrt/storage"
	"burrow/internal/drive/cloudfiles/internal/winrt/storage/provider"
)

// Explorer's Status column shows, after Windows' own icon for what of a file is on this
// disk (which nobody can replace), the properties a provider sets on it:
// StorageProviderItemProperties.SetAsync. Microsoft doesn't say so, but it works for a
// program without a package, for one without administrator rights, for folders, and for
// placeholders without fetching them (measured on Windows Server 2022 and 2025 and on
// Windows 11, about 6 ms each). The mark stays when a placeholder is updated or its
// space freed.

// markID ties what SetMark sets to the definition Register gives the root.
const markID = 1

// defineMark adds the root's one property definition to info.
func defineMark(info *provider.StorageProviderSyncRootInfo, name string) error {
	defs, err := info.GetStorageProviderItemPropertyDefinitions()
	if err != nil {
		return err
	}
	defer defs.Release()
	def, err := provider.NewStorageProviderItemPropertyDefinition()
	if err != nil {
		return err
	}
	defer def.Release()
	if err := def.SetId(markID); err != nil {
		return err
	}
	if err := def.SetDisplayNameResource(name); err != nil {
		return err
	}
	itf, err := def.QueryInterface(ole.NewGUID(provider.GUIDiStorageProviderItemPropertyDefinition))
	if err != nil {
		return err
	}
	defer itf.Release()
	return defs.Append(unsafe.Pointer(itf))
}

// A Marker puts one mark (an icon and the text a person reads when pointing at it) in
// Explorer's Status column.
type Marker struct{ list *itemList }

// NewMarker makes the mark; it is kept until the program ends. icon is "<path>,<index>".
func NewMarker(text, icon string) (*Marker, error) {
	m := &Marker{}
	err := withWinRT(func() error {
		p, err := provider.NewStorageProviderItemProperty()
		if err != nil {
			return err
		}
		defer p.Release()
		if err := errors.Join(p.SetId(markID), p.SetValue(text), p.SetIconResource(icon)); err != nil {
			return err
		}
		itf, err := p.QueryInterface(ole.NewGUID(provider.GUIDiStorageProviderItemProperty))
		if err != nil {
			return err
		}
		m.list = newItemList(unsafe.Pointer(itf))
		return nil
	})
	return m, err
}

// Set marks the file or folder at path. It doesn't fetch the file, and leaves its time
// and its sync state alone. Windows refuses a read-only file, so one is writable for the
// few milliseconds this takes.
func (m *Marker) Set(path string, dir bool) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if at, err := windows.GetFileAttributes(p); err == nil && !dir && at&windows.FILE_ATTRIBUTE_READONLY != 0 {
		if err := windows.SetFileAttributes(p, at&^windows.FILE_ATTRIBUTE_READONLY); err != nil {
			return fmt.Errorf("cloudfiles: mark %s: %w", path, err)
		}
		defer windows.SetFileAttributes(p, at)
	}
	err = withWinRT(func() error {
		item, err := storageItem(path, dir)
		if err != nil {
			return err
		}
		defer item.Release()
		act, err := provider.StorageProviderItemPropertiesSetAsync(item, (*collections.IIterable)(unsafe.Pointer(m.list)))
		if err != nil {
			return err
		}
		defer act.Release()
		return awaitAsync(act, OpLimit)
	})
	if err != nil {
		return fmt.Errorf("cloudfiles: mark %s: %w", path, err)
	}
	// A window that is open shows it only when told.
	_, _, _ = procSHChangeNotify.Call(shcneUpdateItem, shcnfPathW, uintptr(unsafe.Pointer(p)), 0)
	return nil
}

const (
	shcneUpdateItem = 0x2000
	shcnfPathW      = 5
)

var procSHChangeNotify = windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")

// storageItem is StorageFile.GetFileFromPathAsync, or StorageFolder's twin of it. The
// generated bindings never free the path they pass, which adds up over a whole drive.
func storageItem(path string, dir bool) (*storage.IStorageItem, error) {
	class, iid := "Windows.Storage.StorageFile", "5984c710-daf2-43c8-8bb4-a4d3eacfd03f"
	if dir {
		class, iid = "Windows.Storage.StorageFolder", storage.GUIDiStorageFolderStatics
	}
	factory, err := ole.RoGetActivationFactory(class, ole.NewGUID(iid))
	if err != nil {
		return nil, err
	}
	defer factory.Release()
	name, err := ole.NewHString(path)
	if err != nil {
		return nil, err
	}
	defer ole.DeleteHString(name)
	type statics struct {
		ole.IInspectableVtbl
		fromPath uintptr // the first method of both
	}
	var op *foundation.IAsyncOperation
	hr, _, _ := syscall.SyscallN((*statics)(unsafe.Pointer(factory.RawVTable)).fromPath, uintptr(unsafe.Pointer(factory)), uintptr(name), uintptr(unsafe.Pointer(&op)))
	if hr != 0 {
		return nil, ole.NewError(hr)
	}
	defer op.Release()
	if err := awaitAsync(op, OpLimit); err != nil {
		return nil, err
	}
	res, err := op.GetResults()
	if err != nil {
		return nil, err
	}
	f := (*ole.IUnknown)(res)
	defer f.Release()
	item, err := f.QueryInterface(ole.NewGUID(storage.GUIDIStorageItem))
	return (*storage.IStorageItem)(unsafe.Pointer(item)), err
}

// ---------- IIterable<StorageProviderItemProperty> ----------

// WinRT has no list a program can fill without writing one: this is the smallest,
// one item, read by Windows from whatever thread it likes.
type itemList struct {
	vtbl *[7]uintptr
	item unsafe.Pointer
}

type itemIterator struct {
	vtbl *[10]uintptr
	item unsafe.Pointer
	refs int32
	done bool
}

var items struct {
	sync.Mutex
	once      sync.Once
	list      [7]uintptr
	iterator  [10]uintptr
	iterable  ole.GUID
	iterates  ole.GUID
	lists     []*itemList                // for good: one per device
	iterators map[*itemIterator]struct{} // what Windows holds, so that Go doesn't free it
}

const (
	eNoInterface = 0x80004002
	eBounds      = 0x8000000B
)

func newItemList(item unsafe.Pointer) *itemList {
	items.once.Do(func() {
		items.iterators = map[*itemIterator]struct{}{}
		sig := provider.SignatureStorageProviderItemProperty
		items.iterable = *ole.NewGUID(winrt.ParameterizedInstanceGUID(collections.GUIDIIterable, sig))
		items.iterates = *ole.NewGUID(winrt.ParameterizedInstanceGUID("6a79e863-4300-459a-9966-cbb660963ee1", sig))
		addRef := func(o unsafe.Pointer) { (*ole.IUnknown)(o).AddRef() }
		agile := *ole.NewGUID("94ea2b94-e9cc-49e0-c0ff-ee64ca8f5b90")
		known := func(iid *ole.GUID, own ole.GUID) bool {
			return *iid == own || *iid == *ole.IID_IUnknown || *iid == *ole.IID_IInspectable || *iid == agile
		}
		// IInspectable's three, for both
		iids := windows.NewCallback(func(_ unsafe.Pointer, n *uint32, p *unsafe.Pointer) uintptr { *n, *p = 0, nil; return 0 })
		class := windows.NewCallback(func(_ unsafe.Pointer, s *uintptr) uintptr { *s = 0; return 0 })
		trust := windows.NewCallback(func(_ unsafe.Pointer, l *int32) uintptr { *l = 0; return 0 })
		one := windows.NewCallback(func(unsafe.Pointer) uintptr { return 1 })
		items.list = [7]uintptr{
			windows.NewCallback(func(l *itemList, iid *ole.GUID, out *unsafe.Pointer) uintptr {
				if !known(iid, items.iterable) {
					*out = nil
					return eNoInterface
				}
				*out = unsafe.Pointer(l)
				return 0
			}), one, one, iids, class, trust,
			windows.NewCallback(func(l *itemList, out *unsafe.Pointer) uintptr {
				it := &itemIterator{vtbl: &items.iterator, item: l.item, refs: 1}
				items.Lock()
				items.iterators[it] = struct{}{}
				items.Unlock()
				*out = unsafe.Pointer(it)
				return 0
			}),
		}
		items.iterator = [10]uintptr{
			windows.NewCallback(func(it *itemIterator, iid *ole.GUID, out *unsafe.Pointer) uintptr {
				if !known(iid, items.iterates) {
					*out = nil
					return eNoInterface
				}
				atomic.AddInt32(&it.refs, 1)
				*out = unsafe.Pointer(it)
				return 0
			}),
			windows.NewCallback(func(it *itemIterator) uintptr { return uintptr(atomic.AddInt32(&it.refs, 1)) }),
			windows.NewCallback(func(it *itemIterator) uintptr {
				n := atomic.AddInt32(&it.refs, -1)
				if n == 0 {
					items.Lock()
					delete(items.iterators, it)
					items.Unlock()
				}
				return uintptr(n)
			}), iids, class, trust,
			windows.NewCallback(func(it *itemIterator, out *unsafe.Pointer) uintptr { // Current
				if it.done {
					*out = nil
					return eBounds
				}
				addRef(it.item)
				*out = it.item
				return 0
			}),
			windows.NewCallback(func(it *itemIterator, has *bool) uintptr { *has = !it.done; return 0 }),
			windows.NewCallback(func(it *itemIterator, has *bool) uintptr { it.done, *has = true, false; return 0 }), // MoveNext
			windows.NewCallback(func(it *itemIterator, room uintptr, out *unsafe.Pointer, n *uint32) uintptr { // GetMany
				*n = 0
				if uint32(room) > 0 && !it.done {
					addRef(it.item)
					*out, *n, it.done = it.item, 1, true
				}
				return 0
			}),
		}
	})
	l := &itemList{vtbl: &items.list, item: item}
	items.Lock()
	items.lists = append(items.lists, l)
	items.Unlock()
	return l
}
