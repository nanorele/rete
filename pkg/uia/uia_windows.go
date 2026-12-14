//go:build windows && (amd64 || arm64)

package uia

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Property uintptr

const (
	PropName         Property = 30005
	PropAutomationID Property = 30011
	PropClassName    Property = 30012
	PropIsSelected   Property = 30079
)

var ErrPattern = errors.New("ui automation pattern is unavailable")

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	oleaut32             = windows.NewLazySystemDLL("oleaut32.dll")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procSysAllocString   = oleaut32.NewProc("SysAllocString")
	procSysFreeString    = oleaut32.NewProc("SysFreeString")
	procSysStringLen     = oleaut32.NewProc("SysStringLen")
	procVariantClear     = oleaut32.NewProc("VariantClear")
	procRtlMoveMemory    = windows.NewLazySystemDLL("kernel32.dll").NewProc("RtlMoveMemory")

	clsidUIAutomation = windows.GUID{Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201, Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidUIAutomation   = windows.GUID{Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a, Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}

	iidInvokePattern        = windows.GUID{Data1: 0xfb377fbe, Data2: 0x8ea6, Data3: 0x46d5, Data4: [8]byte{0x9c, 0x73, 0x64, 0x99, 0x64, 0x2d, 0x30, 0x59}}
	iidSelectionItemPattern = windows.GUID{Data1: 0xa8efa66a, Data2: 0x0fda, Data3: 0x421a, Data4: [8]byte{0x91, 0x94, 0x38, 0x02, 0x1f, 0x35, 0x78, 0xea}}
	iidLegacyPattern        = windows.GUID{Data1: 0x828055ad, Data2: 0x355b, Data3: 0x4435, Data4: [8]byte{0x86, 0xd5, 0x3b, 0x51, 0xc1, 0x4a, 0x9b, 0x1b}}
)

const (
	scopeDescendants        = 4
	patternInvoke           = 10000
	patternSelectionItem    = 10010
	patternLegacy           = 10018
	rpcChangedMode          = 0x80010106
	vtBool                  = 11
	vtBSTR                  = 8
	iuaElementFromHandle    = 6
	iuaRawViewWalker        = 16
	iuaCreateCacheRequest   = 20
	iuaCreateTrueCond       = 21
	iuaCreatePropertyCond   = 23
	elemFindFirst           = 5
	elemFindAllBuildCache   = 8
	elemGetCachedProperty   = 12
	elemGetCurrentPatternAs = 14
	elemCurrentClassName    = 30
	elemCurrentBoundRect    = 43
	arrLength               = 3
	arrElement              = 4
	cacheAddProperty        = 3
	walkerParent            = 3
	walkerFirstChild        = 4
	walkerNextSibling       = 6
	selectionItemSelect     = 3
	invokeInvoke            = 3
	legacyDoDefault         = 4
	comRelease              = 2
)

type Rect struct{ Left, Top, Right, Bottom int32 }

type Element struct{ vtbl *[64]uintptr }

func (e *Element) call(i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(e.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(e))}, args...)...)
	return r
}

func (e *Element) Release() {
	if e != nil {
		e.call(comRelease)
	}
}

type variant struct {
	vt  uint16
	_   [3]uint16
	val uintptr
	_   uintptr
}

func bstrText(b uintptr) string {
	if b == 0 {
		return ""
	}
	n, _, _ := procSysStringLen.Call(b)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n)
	_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), b, n*2)
	return windows.UTF16ToString(buf)
}

func newBSTR(s string) uintptr {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return 0
	}
	b, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(p)))
	return b
}

func (e *Element) CachedString(prop Property) string {
	var v variant
	if e.call(elemGetCachedProperty, uintptr(prop), uintptr(unsafe.Pointer(&v))) != 0 {
		return ""
	}
	defer procVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	if v.vt != vtBSTR {
		return ""
	}
	return bstrText(v.val)
}

func (e *Element) CachedBool(prop Property) bool {
	var v variant
	if e.call(elemGetCachedProperty, uintptr(prop), uintptr(unsafe.Pointer(&v))) != 0 {
		return false
	}
	defer procVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	return v.vt == vtBool && uint16(v.val) != 0
}

func (e *Element) ClassName() string {
	var b uintptr
	if e.call(elemCurrentClassName, uintptr(unsafe.Pointer(&b))) != 0 {
		return ""
	}
	defer procSysFreeString.Call(b)
	return bstrText(b)
}

func (e *Element) BoundingRect() (Rect, bool) {
	var r Rect
	if e.call(elemCurrentBoundRect, uintptr(unsafe.Pointer(&r))) != 0 {
		return Rect{}, false
	}
	return r, true
}

func (e *Element) pattern(id uintptr, iid *windows.GUID, method int) error {
	var p *Element
	if e.call(elemGetCurrentPatternAs, id, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&p))) != 0 || p == nil {
		return ErrPattern
	}
	defer p.Release()
	if p.call(method) != 0 {
		return ErrPattern
	}
	return nil
}

func (e *Element) Select() error {
	return e.pattern(patternSelectionItem, &iidSelectionItemPattern, selectionItemSelect)
}

func (e *Element) Press() error {
	if e.pattern(patternInvoke, &iidInvokePattern, invokeInvoke) == nil {
		return nil
	}
	return e.pattern(patternLegacy, &iidLegacyPattern, legacyDoDefault)
}

type Automation struct {
	auto   *Element
	walker *Element
	every  *Element
	cache  *Element
	uninit bool
}

func New(cached ...Property) (*Automation, error) {
	a := &Automation{}
	switch err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); {
	case err == nil || errors.Is(err, syscall.Errno(1)):
		a.uninit = true
	case !errors.Is(err, syscall.Errno(rpcChangedMode)):
		return nil, err
	}
	if r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidUIAutomation)), 0, 1,
		uintptr(unsafe.Pointer(&iidUIAutomation)), uintptr(unsafe.Pointer(&a.auto))); r != 0 || a.auto == nil {
		a.Release()
		return nil, errors.New("ui automation is unavailable")
	}
	if a.auto.call(iuaRawViewWalker, uintptr(unsafe.Pointer(&a.walker))) != 0 ||
		a.auto.call(iuaCreateTrueCond, uintptr(unsafe.Pointer(&a.every))) != 0 ||
		a.auto.call(iuaCreateCacheRequest, uintptr(unsafe.Pointer(&a.cache))) != 0 {
		a.Release()
		return nil, errors.New("ui automation helpers are unavailable")
	}
	for _, id := range cached {
		if a.cache.call(cacheAddProperty, uintptr(id)) != 0 {
			a.Release()
			return nil, errors.New("ui automation cannot cache a property")
		}
	}
	return a, nil
}

func (a *Automation) Release() {
	if a == nil {
		return
	}
	for _, o := range []*Element{a.cache, a.every, a.walker, a.auto} {
		o.Release()
	}
	a.cache, a.every, a.walker, a.auto = nil, nil, nil, nil
	if a.uninit {
		windows.CoUninitialize()
		a.uninit = false
	}
}

func (a *Automation) FromHandle(hwnd uintptr) *Element {
	var root *Element
	if a.auto.call(iuaElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))) != 0 {
		return nil
	}
	return root
}

func (a *Automation) FindFirst(from *Element, prop Property, value string) *Element {
	b := newBSTR(value)
	if b == 0 {
		return nil
	}
	defer procSysFreeString.Call(b)
	v := variant{vt: vtBSTR, val: b}
	var cond *Element
	if a.auto.call(iuaCreatePropertyCond, uintptr(prop), uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&cond))) != 0 || cond == nil {
		return nil
	}
	defer cond.Release()
	var found *Element
	if from.call(elemFindFirst, scopeDescendants, uintptr(unsafe.Pointer(cond)), uintptr(unsafe.Pointer(&found))) != 0 {
		return nil
	}
	return found
}

func (a *Automation) EachDescendant(from *Element, fn func(e *Element) bool) bool {
	var arr *Element
	if from.call(elemFindAllBuildCache, scopeDescendants, uintptr(unsafe.Pointer(a.every)), uintptr(unsafe.Pointer(a.cache)), uintptr(unsafe.Pointer(&arr))) != 0 || arr == nil {
		return false
	}
	defer arr.Release()
	var n int32
	arr.call(arrLength, uintptr(unsafe.Pointer(&n)))
	for k := int32(0); k < n; k++ {
		var e *Element
		if arr.call(arrElement, uintptr(k), uintptr(unsafe.Pointer(&e))) != 0 || e == nil {
			continue
		}
		more := fn(e)
		e.Release()
		if !more {
			break
		}
	}
	return true
}

func (a *Automation) walk(method int, e *Element) *Element {
	var out *Element
	if a.walker.call(method, uintptr(unsafe.Pointer(e)), uintptr(unsafe.Pointer(&out))) != 0 {
		return nil
	}
	return out
}

func (a *Automation) Parent(e *Element) *Element { return a.walk(walkerParent, e) }

func (a *Automation) FirstChild(e *Element) *Element { return a.walk(walkerFirstChild, e) }

func (a *Automation) NextSibling(e *Element) *Element { return a.walk(walkerNextSibling, e) }
