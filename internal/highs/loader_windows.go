//go:build windows

package highs

import (
	"math"
	"syscall"
	"unsafe"
)

var (
	procVersion               *syscall.LazyProc
	procCreate                *syscall.LazyProc
	procDestroy               *syscall.LazyProc
	procSetBoolOptionValue    *syscall.LazyProc
	procSetIntOptionValue     *syscall.LazyProc
	procSetDoubleOptionValue  *syscall.LazyProc
	procSetStringOptionValue  *syscall.LazyProc
	procPassMip               *syscall.LazyProc
	procRun                   *syscall.LazyProc
	procGetModelStatus        *syscall.LazyProc
	procGetSolution           *syscall.LazyProc
	procGetDoubleInfoValue    *syscall.LazyProc
	procGetIntInfoValue       *syscall.LazyProc
	procAddRow                *syscall.LazyProc
	procChangeColCost         *syscall.LazyProc
	procChangeColsCostByRange *syscall.LazyProc
	procChangeColBounds       *syscall.LazyProc
	procChangeObjectiveSense  *syscall.LazyProc
)

func cstr(s string) uintptr {
	b, _ := syscall.BytePtrFromString(s)
	return uintptr(unsafe.Pointer(b))
}

func goString(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	base := *(*unsafe.Pointer)(unsafe.Pointer(&ptr))
	var bytes []byte
	for i := uintptr(0); i < 4096; i++ {
		b := *(*byte)(unsafe.Add(base, i))
		if b == 0 {
			break
		}
		bytes = append(bytes, b)
	}
	return string(bytes)
}

func loadLibrary(path string) error {
	dll := syscall.NewLazyDLL(path)
	if err := dll.Load(); err != nil {
		return err
	}
	procVersion = dll.NewProc("Highs_version")
	procCreate = dll.NewProc("Highs_create")
	procDestroy = dll.NewProc("Highs_destroy")
	procSetBoolOptionValue = dll.NewProc("Highs_setBoolOptionValue")
	procSetIntOptionValue = dll.NewProc("Highs_setIntOptionValue")
	procSetDoubleOptionValue = dll.NewProc("Highs_setDoubleOptionValue")
	procSetStringOptionValue = dll.NewProc("Highs_setStringOptionValue")
	procPassMip = dll.NewProc("Highs_passMip")
	procRun = dll.NewProc("Highs_run")
	procGetModelStatus = dll.NewProc("Highs_getModelStatus")
	procGetSolution = dll.NewProc("Highs_getSolution")
	procGetDoubleInfoValue = dll.NewProc("Highs_getDoubleInfoValue")
	procGetIntInfoValue = dll.NewProc("Highs_getIntInfoValue")
	procAddRow = dll.NewProc("Highs_addRow")
	procChangeColCost = dll.NewProc("Highs_changeColCost")
	procChangeColsCostByRange = dll.NewProc("Highs_changeColsCostByRange")
	procChangeColBounds = dll.NewProc("Highs_changeColBounds")
	procChangeObjectiveSense = dll.NewProc("Highs_changeObjectiveSense")
	return nil
}

func cHighsVersion() string {
	r, _, _ := procVersion.Call()
	return goString(r)
}

func cHighsCreate() uintptr {
	r, _, _ := procCreate.Call()
	return r
}

func cHighsDestroy(h uintptr) {
	procDestroy.Call(h)
}

func cHighsSetBoolOptionValue(h uintptr, name string, v int32) int32 {
	r, _, _ := procSetBoolOptionValue.Call(h, cstr(name), uintptr(v))
	return int32(r)
}

func cHighsSetIntOptionValue(h uintptr, name string, v int32) int32 {
	r, _, _ := procSetIntOptionValue.Call(h, cstr(name), uintptr(v))
	return int32(r)
}

func cHighsSetDoubleOptionValue(h uintptr, name string, v float64) int32 {
	r, _, _ := procSetDoubleOptionValue.Call(h, cstr(name), uintptr(math.Float64bits(v)))
	return int32(r)
}

func cHighsSetStringOptionValue(h uintptr, name, v string) int32 {
	r, _, _ := procSetStringOptionValue.Call(h, cstr(name), cstr(v))
	return int32(r)
}

func cHighsPassMip(
	h uintptr,
	numCol, numRow, numNz, aFormat, sense int32,
	offset float64,
	colCost, colLower, colUpper, rowLower, rowUpper *float64,
	aStart, aIndex *int32,
	aValue *float64,
	integrality *int32,
) int32 {
	r, _, _ := procPassMip.Call(
		h,
		uintptr(numCol),
		uintptr(numRow),
		uintptr(numNz),
		uintptr(aFormat),
		uintptr(sense),
		uintptr(math.Float64bits(offset)),
		uintptr(unsafe.Pointer(colCost)),
		uintptr(unsafe.Pointer(colLower)),
		uintptr(unsafe.Pointer(colUpper)),
		uintptr(unsafe.Pointer(rowLower)),
		uintptr(unsafe.Pointer(rowUpper)),
		uintptr(unsafe.Pointer(aStart)),
		uintptr(unsafe.Pointer(aIndex)),
		uintptr(unsafe.Pointer(aValue)),
		uintptr(unsafe.Pointer(integrality)),
	)
	return int32(r)
}

func cHighsRun(h uintptr) int32 {
	r, _, _ := procRun.Call(h)
	return int32(r)
}

func cHighsGetModelStatus(h uintptr) int32 {
	r, _, _ := procGetModelStatus.Call(h)
	return int32(r)
}

func cHighsGetSolution(h uintptr, colVal, colDual, rowVal, rowDual *float64) int32 {
	r, _, _ := procGetSolution.Call(
		h,
		uintptr(unsafe.Pointer(colVal)),
		uintptr(unsafe.Pointer(colDual)),
		uintptr(unsafe.Pointer(rowVal)),
		uintptr(unsafe.Pointer(rowDual)),
	)
	return int32(r)
}

func cHighsGetDoubleInfoValue(h uintptr, name string, out *float64) int32 {
	r, _, _ := procGetDoubleInfoValue.Call(h, cstr(name), uintptr(unsafe.Pointer(out)))
	return int32(r)
}

func cHighsGetIntInfoValue(h uintptr, name string, out *int32) int32 {
	r, _, _ := procGetIntInfoValue.Call(h, cstr(name), uintptr(unsafe.Pointer(out)))
	return int32(r)
}

func cHighsAddRow(h uintptr, lower, upper float64, numNewNz int32, idx *int32, val *float64) int32 {
	r, _, _ := procAddRow.Call(
		h,
		uintptr(math.Float64bits(lower)),
		uintptr(math.Float64bits(upper)),
		uintptr(numNewNz),
		uintptr(unsafe.Pointer(idx)),
		uintptr(unsafe.Pointer(val)),
	)
	return int32(r)
}

func cHighsChangeColCost(h uintptr, col int32, cost float64) int32 {
	r, _, _ := procChangeColCost.Call(h, uintptr(col), uintptr(math.Float64bits(cost)))
	return int32(r)
}

func cHighsChangeColsCostByRange(h uintptr, fromCol, toCol int32, costs *float64) int32 {
	r, _, _ := procChangeColsCostByRange.Call(h, uintptr(fromCol), uintptr(toCol), uintptr(unsafe.Pointer(costs)))
	return int32(r)
}

func cHighsChangeColBounds(h uintptr, col int32, lower, upper float64) int32 {
	r, _, _ := procChangeColBounds.Call(h, uintptr(col), uintptr(math.Float64bits(lower)), uintptr(math.Float64bits(upper)))
	return int32(r)
}

func cHighsChangeObjectiveSense(h uintptr, sense int32) int32 {
	r, _, _ := procChangeObjectiveSense.Call(h, uintptr(sense))
	return int32(r)
}
