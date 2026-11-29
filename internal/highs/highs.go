package highs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

const (
	StatusError   = -1
	StatusOK      = 0
	StatusWarning = 1

	MatrixFormatColwise = 1
	MatrixFormatRowwise = 2

	ObjSenseMinimize = 1
	ObjSenseMaximize = -1

	VarTypeContinuous = 0
	VarTypeInteger    = 1

	ModelStatusNotset            = 0
	ModelStatusLoadError         = 1
	ModelStatusModelError        = 2
	ModelStatusPresolveError     = 3
	ModelStatusSolveError        = 4
	ModelStatusPostsolveError    = 5
	ModelStatusModelEmpty        = 6
	ModelStatusOptimal           = 7
	ModelStatusInfeasible        = 8
	ModelStatusUnboundedOrInfeas = 9
	ModelStatusUnbounded         = 10
	ModelStatusObjectiveBound    = 11
	ModelStatusObjectiveTarget   = 12
	ModelStatusTimeLimit         = 13
	ModelStatusIterationLimit    = 14
	ModelStatusUnknown           = 15
	ModelStatusSolutionLimit     = 16
	ModelStatusInterrupt         = 17

	Inf = 1e200
)

var (
	initMu      sync.Mutex
	initialized bool
	loadedPath  string
)

// DefaultLibraryNames returns candidate shared library filenames for the current OS.
func DefaultLibraryNames() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"libhighs.dylib"}
	case "windows":
		return []string{"highs.dll", "libhighs.dll"}
	default:
		return []string{"libhighs.so"}
	}
}

// ResolveLibraryPath locates the HiGHS shared library from an explicit path,
// executable directory, or workspace bundled/<os>-<arch> directory.
func ResolveLibraryPath(explicit string) (string, error) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err == nil {
			return explicit, nil
		}
		return "", fmt.Errorf("libhighs not found at %q", explicit)
	}

	var candidates []string
	names := DefaultLibraryNames()

	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		for _, n := range names {
			candidates = append(candidates,
				filepath.Join(exeDir, n),
				filepath.Join(exeDir, "..", "Frameworks", n),
				filepath.Join(exeDir, "..", "Resources", n),
			)
		}
	}

	plat := runtime.GOOS + "-" + runtime.GOARCH
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for i := 0; i < 6; i++ {
			for _, n := range names {
				candidates = append(candidates, filepath.Join(dir, "bundled", plat, n))
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	return "", fmt.Errorf("could not locate HiGHS shared library (%v)", names)
}

// Init loads the HiGHS shared library once. Subsequent calls are no-ops once loaded.
func Init(libPath string) error {
	initMu.Lock()
	defer initMu.Unlock()
	if initialized {
		return nil
	}
	resolved, err := ResolveLibraryPath(libPath)
	if err != nil {
		return err
	}
	if err := loadLibrary(resolved); err != nil {
		return fmt.Errorf("load %s: %w", resolved, err)
	}
	loadedPath = resolved
	initialized = true
	return nil
}

// LoadedPath returns the path of the loaded HiGHS shared library, if initialized.
func LoadedPath() string {
	initMu.Lock()
	defer initMu.Unlock()
	return loadedPath
}

// Highs wraps a HiGHS C API solver instance.
type Highs struct {
	ptr uintptr
}

// Version returns the HiGHS library version string.
func Version() (string, error) {
	if err := Init(""); err != nil {
		return "", err
	}
	return cHighsVersion(), nil
}

// Create allocates a new HiGHS solver instance. Call Destroy when done.
func Create() (*Highs, error) {
	if err := Init(""); err != nil {
		return nil, err
	}
	ptr := cHighsCreate()
	if ptr == 0 {
		return nil, errors.New("Highs_create returned nil")
	}
	return &Highs{ptr: ptr}, nil
}

// Destroy frees the underlying HiGHS solver instance.
func (h *Highs) Destroy() {
	if h != nil && h.ptr != 0 {
		cHighsDestroy(h.ptr)
		h.ptr = 0
	}
}

func checkStatus(op string, status int32) error {
	if status == StatusError {
		return fmt.Errorf("highs %s failed (status=%d)", op, status)
	}
	return nil
}

// SetBoolOption sets a boolean HiGHS option.
func (h *Highs) SetBoolOption(name string, val bool) error {
	v := int32(0)
	if val {
		v = 1
	}
	return checkStatus("setBoolOption("+name+")", cHighsSetBoolOptionValue(h.ptr, name, v))
}

// SetIntOption sets an integer HiGHS option.
func (h *Highs) SetIntOption(name string, val int) error {
	return checkStatus("setIntOption("+name+")", cHighsSetIntOptionValue(h.ptr, name, int32(val)))
}

// SetDoubleOption sets a floating-point HiGHS option.
func (h *Highs) SetDoubleOption(name string, val float64) error {
	return checkStatus("setDoubleOption("+name+")", cHighsSetDoubleOptionValue(h.ptr, name, val))
}

// SetStringOption sets a string HiGHS option.
func (h *Highs) SetStringOption(name, val string) error {
	return checkStatus("setStringOption("+name+")", cHighsSetStringOptionValue(h.ptr, name, val))
}

// PassMip passes a complete MIP model in column-wise CSC format.
func (h *Highs) PassMip(
	numCol, numRow, numNz int,
	aFormat, sense int,
	offset float64,
	colCost, colLower, colUpper []float64,
	rowLower, rowUpper []float64,
	aStart, aIndex []int32,
	aValue []float64,
	integrality []int32,
) error {
	if numCol == 0 {
		return errors.New("highs PassMip: numCol must be > 0")
	}
	var rowLowerPtr, rowUpperPtr *float64
	if numRow > 0 {
		rowLowerPtr = &rowLower[0]
		rowUpperPtr = &rowUpper[0]
	}
	var aStartPtr, aIndexPtr *int32
	var aValuePtr *float64
	if len(aStart) > 0 {
		aStartPtr = &aStart[0]
	}
	if numNz > 0 {
		aIndexPtr = &aIndex[0]
		aValuePtr = &aValue[0]
	}
	var integPtr *int32
	if len(integrality) > 0 {
		integPtr = &integrality[0]
	}
	st := cHighsPassMip(
		h.ptr,
		int32(numCol),
		int32(numRow),
		int32(numNz),
		int32(aFormat),
		int32(sense),
		offset,
		&colCost[0],
		&colLower[0],
		&colUpper[0],
		rowLowerPtr,
		rowUpperPtr,
		aStartPtr,
		aIndexPtr,
		aValuePtr,
		integPtr,
	)
	return checkStatus("passMip", st)
}

// Run solves the loaded model and returns the resulting model status.
func (h *Highs) Run() (int, error) {
	st := cHighsRun(h.ptr)
	if err := checkStatus("run", st); err != nil {
		return int(cHighsGetModelStatus(h.ptr)), err
	}
	return int(cHighsGetModelStatus(h.ptr)), nil
}

// GetModelStatus returns the current HiGHS model status code.
func (h *Highs) GetModelStatus() int {
	return int(cHighsGetModelStatus(h.ptr))
}

// GetSolution populates colValue (and optionally rowValue if non-nil) from HiGHS.
func (h *Highs) GetSolution(colValue, rowValue []float64) error {
	var colPtr, rowPtr *float64
	if len(colValue) > 0 {
		colPtr = &colValue[0]
	}
	if len(rowValue) > 0 {
		rowPtr = &rowValue[0]
	}
	st := cHighsGetSolution(h.ptr, colPtr, nil, rowPtr, nil)
	return checkStatus("getSolution", st)
}

// GetDoubleInfo reads a floating-point info value such as "objective_function_value".
func (h *Highs) GetDoubleInfo(name string) (float64, error) {
	var out float64
	st := cHighsGetDoubleInfoValue(h.ptr, name, &out)
	return out, checkStatus("getDoubleInfo("+name+")", st)
}

// GetIntInfo reads an integer info value such as "primal_solution_status".
func (h *Highs) GetIntInfo(name string) (int, error) {
	var out int32
	st := cHighsGetIntInfoValue(h.ptr, name, &out)
	return int(out), checkStatus("getIntInfo("+name+")", st)
}

// AddRow appends a single linear constraint to the loaded model.
func (h *Highs) AddRow(lower, upper float64, indices []int32, values []float64) error {
	var idxPtr *int32
	var valPtr *float64
	if len(indices) > 0 {
		idxPtr = &indices[0]
		valPtr = &values[0]
	}
	st := cHighsAddRow(h.ptr, lower, upper, int32(len(indices)), idxPtr, valPtr)
	return checkStatus("addRow", st)
}

// ChangeColCost updates the objective coefficient of a single column.
func (h *Highs) ChangeColCost(col int, cost float64) error {
	st := cHighsChangeColCost(h.ptr, int32(col), cost)
	return checkStatus("changeColCost", st)
}

// ChangeColsCostByRange updates objective coefficients for columns [fromCol, toCol].
func (h *Highs) ChangeColsCostByRange(fromCol, toCol int, costs []float64) error {
	if toCol < fromCol || len(costs) == 0 {
		return nil
	}
	st := cHighsChangeColsCostByRange(h.ptr, int32(fromCol), int32(toCol), &costs[0])
	return checkStatus("changeColsCostByRange", st)
}

// ChangeColBounds updates lower and upper bounds of a single column.
func (h *Highs) ChangeColBounds(col int, lower, upper float64) error {
	st := cHighsChangeColBounds(h.ptr, int32(col), lower, upper)
	return checkStatus("changeColBounds", st)
}

// ChangeObjectiveSense sets ObjSenseMinimize (1) or ObjSenseMaximize (-1).
func (h *Highs) ChangeObjectiveSense(sense int) error {
	st := cHighsChangeObjectiveSense(h.ptr, int32(sense))
	return checkStatus("changeObjectiveSense", st)
}
