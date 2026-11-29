//go:build darwin || linux

package highs

import "github.com/ebitengine/purego"

var (
	cHighsVersion               func() string
	cHighsCreate                func() uintptr
	cHighsDestroy               func(uintptr)
	cHighsSetBoolOptionValue    func(uintptr, string, int32) int32
	cHighsSetIntOptionValue     func(uintptr, string, int32) int32
	cHighsSetDoubleOptionValue  func(uintptr, string, float64) int32
	cHighsSetStringOptionValue  func(uintptr, string, string) int32
	cHighsPassMip               func(uintptr, int32, int32, int32, int32, int32, float64, *float64, *float64, *float64, *float64, *float64, *int32, *int32, *float64, *int32) int32
	cHighsRun                   func(uintptr) int32
	cHighsGetModelStatus        func(uintptr) int32
	cHighsGetSolution           func(uintptr, *float64, *float64, *float64, *float64) int32
	cHighsGetDoubleInfoValue    func(uintptr, string, *float64) int32
	cHighsGetIntInfoValue       func(uintptr, string, *int32) int32
	cHighsAddRow                func(uintptr, float64, float64, int32, *int32, *float64) int32
	cHighsChangeColCost         func(uintptr, int32, float64) int32
	cHighsChangeColsCostByRange func(uintptr, int32, int32, *float64) int32
	cHighsChangeColBounds       func(uintptr, int32, float64, float64) int32
	cHighsChangeObjectiveSense  func(uintptr, int32) int32
)

func loadLibrary(path string) error {
	lib, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	purego.RegisterLibFunc(&cHighsVersion, lib, "Highs_version")
	purego.RegisterLibFunc(&cHighsCreate, lib, "Highs_create")
	purego.RegisterLibFunc(&cHighsDestroy, lib, "Highs_destroy")
	purego.RegisterLibFunc(&cHighsSetBoolOptionValue, lib, "Highs_setBoolOptionValue")
	purego.RegisterLibFunc(&cHighsSetIntOptionValue, lib, "Highs_setIntOptionValue")
	purego.RegisterLibFunc(&cHighsSetDoubleOptionValue, lib, "Highs_setDoubleOptionValue")
	purego.RegisterLibFunc(&cHighsSetStringOptionValue, lib, "Highs_setStringOptionValue")
	purego.RegisterLibFunc(&cHighsPassMip, lib, "Highs_passMip")
	purego.RegisterLibFunc(&cHighsRun, lib, "Highs_run")
	purego.RegisterLibFunc(&cHighsGetModelStatus, lib, "Highs_getModelStatus")
	purego.RegisterLibFunc(&cHighsGetSolution, lib, "Highs_getSolution")
	purego.RegisterLibFunc(&cHighsGetDoubleInfoValue, lib, "Highs_getDoubleInfoValue")
	purego.RegisterLibFunc(&cHighsGetIntInfoValue, lib, "Highs_getIntInfoValue")
	purego.RegisterLibFunc(&cHighsAddRow, lib, "Highs_addRow")
	purego.RegisterLibFunc(&cHighsChangeColCost, lib, "Highs_changeColCost")
	purego.RegisterLibFunc(&cHighsChangeColsCostByRange, lib, "Highs_changeColsCostByRange")
	purego.RegisterLibFunc(&cHighsChangeColBounds, lib, "Highs_changeColBounds")
	purego.RegisterLibFunc(&cHighsChangeObjectiveSense, lib, "Highs_changeObjectiveSense")
	return nil
}
