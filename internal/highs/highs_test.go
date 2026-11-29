package highs

import (
	"math"
	"testing"
)

func TestHighsVersionAndKnapsackMIP(t *testing.T) {
	ver, err := Version()
	if err != nil {
		t.Fatalf("Version() failed: %v", err)
	}
	if ver == "" {
		t.Fatal("expected non-empty HiGHS version")
	}
	t.Logf("Loaded HiGHS version %s from %s", ver, LoadedPath())

	h, err := Create()
	if err != nil {
		t.Fatalf("Create() failed: %v", err)
	}
	defer h.Destroy()

	if err := h.SetBoolOption("output_flag", false); err != nil {
		t.Fatalf("SetBoolOption failed: %v", err)
	}

	// Maximize 10*x0 + 6*x1 + 4*x2
	// subject to: 4*x0 + 3*x1 + 2*x2 <= 5, x_i in {0,1}
	// Optimal: x0=1, x1=0, x2=0 -> obj = 10 (wait: x1+x2 = 10, x0=1 -> 4<=5 -> 10; x1+x2=3+2<=5 -> 6+4=10)
	// Use 11*x0 + 6*x1 + 4*x2 so x0=1 (obj=11) is uniquely optimal.
	colCost := []float64{11, 6, 4}
	colLower := []float64{0, 0, 0}
	colUpper := []float64{1, 1, 1}
	rowLower := []float64{-Inf}
	rowUpper := []float64{5}
	aStart := []int32{0, 1, 2}
	aIndex := []int32{0, 0, 0}
	aValue := []float64{4, 3, 2}
	integrality := []int32{VarTypeInteger, VarTypeInteger, VarTypeInteger}

	if err := h.PassMip(
		3, 1, 3,
		MatrixFormatColwise, ObjSenseMaximize, 0,
		colCost, colLower, colUpper,
		rowLower, rowUpper,
		aStart, aIndex, aValue,
		integrality,
	); err != nil {
		t.Fatalf("PassMip failed: %v", err)
	}

	status, err := h.Run()
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if status != ModelStatusOptimal {
		t.Fatalf("expected ModelStatusOptimal (%d), got %d", ModelStatusOptimal, status)
	}

	obj, err := h.GetDoubleInfo("objective_function_value")
	if err != nil {
		t.Fatalf("GetDoubleInfo failed: %v", err)
	}
	if math.Abs(obj-11.0) > 1e-6 {
		t.Fatalf("expected objective 11.0, got %v", obj)
	}

	sol := make([]float64, 3)
	if err := h.GetSolution(sol, nil); err != nil {
		t.Fatalf("GetSolution failed: %v", err)
	}
	if math.Round(sol[0]) != 1 || math.Round(sol[1]) != 0 || math.Round(sol[2]) != 0 {
		t.Fatalf("unexpected solution: %v", sol)
	}
}
