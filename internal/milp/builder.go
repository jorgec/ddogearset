package milp

import (
	"fmt"
	"sort"

	"goGearset/internal/highs"
)

// Term represents coeff * x[col] in a linear expression.
type Term struct {
	Col   int
	Coeff float64
}

// LinExpr represents a linear expression Sum(coeff * x[col]) + Const.
type LinExpr struct {
	Terms []Term
	Const float64
}

// AddTerm appends coeff * x[col] if coeff != 0.
func (e *LinExpr) AddTerm(col int, coeff float64) {
	if coeff == 0 {
		return
	}
	e.Terms = append(e.Terms, Term{Col: col, Coeff: coeff})
}

// AddExpr adds another LinExpr scaled by scale.
func (e *LinExpr) AddExpr(other LinExpr, scale float64) {
	if scale == 0 {
		return
	}
	e.Const += scale * other.Const
	for _, t := range other.Terms {
		if t.Coeff != 0 {
			e.Terms = append(e.Terms, Term{Col: t.Col, Coeff: scale * t.Coeff})
		}
	}
}

// Eval evaluates the expression against a primal solution vector.
func (e LinExpr) Eval(sol []float64) float64 {
	v := e.Const
	for _, t := range e.Terms {
		if t.Col >= 0 && t.Col < len(sol) {
			v += t.Coeff * sol[t.Col]
		}
	}
	return v
}

type rowEntry struct {
	lb, ub float64
	cols   []int32
	vals   []float64
}

// Builder accumulates variables and linear constraints and compiles them to
// HiGHS column-wise CSC format.
type Builder struct {
	colLower    []float64
	colUpper    []float64
	integrality []int32
	rows        []rowEntry
}

// NewBuilder creates an empty MILP model builder.
func NewBuilder() *Builder {
	return &Builder{}
}

// NumCols returns the current variable count.
func (b *Builder) NumCols() int { return len(b.colLower) }

// NumRows returns the current constraint count.
func (b *Builder) NumRows() int { return len(b.rows) }

// AddVar adds a variable with bounds [lb, ub] and integrality type.
func (b *Builder) AddVar(lb, ub float64, integ int32) int {
	col := len(b.colLower)
	b.colLower = append(b.colLower, lb)
	b.colUpper = append(b.colUpper, ub)
	b.integrality = append(b.integrality, integ)
	return col
}

// AddBinary adds a binary variable in {0, 1}.
func (b *Builder) AddBinary() int {
	return b.AddVar(0, 1, highs.VarTypeInteger)
}

// AddInt adds an integer variable in [lb, ub].
func (b *Builder) AddInt(lb, ub float64) int {
	return b.AddVar(lb, ub, highs.VarTypeInteger)
}

// AddCont adds a continuous variable in [lb, ub].
func (b *Builder) AddCont(lb, ub float64) int {
	return b.AddVar(lb, ub, highs.VarTypeContinuous)
}

func collapseTerms(terms []Term) ([]int32, []float64) {
	if len(terms) == 0 {
		return nil, nil
	}
	sorted := make([]Term, len(terms))
	copy(sorted, terms)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Col < sorted[j].Col })

	cols := make([]int32, 0, len(sorted))
	vals := make([]float64, 0, len(sorted))
	for _, t := range sorted {
		if t.Coeff == 0 {
			continue
		}
		if n := len(cols); n > 0 && int(cols[n-1]) == t.Col {
			vals[n-1] += t.Coeff
		} else {
			cols = append(cols, int32(t.Col))
			vals = append(vals, t.Coeff)
		}
	}
	// Drop any coefficients that summed to exact zero.
	outCols := cols[:0]
	outVals := vals[:0]
	for i := range cols {
		if vals[i] != 0 {
			outCols = append(outCols, cols[i])
			outVals = append(outVals, vals[i])
		}
	}
	return outCols, outVals
}

// AddRow adds lb <= expr <= ub.
func (b *Builder) AddRow(lb, ub float64, expr LinExpr) {
	if lb > -highs.Inf {
		lb -= expr.Const
	}
	if ub < highs.Inf {
		ub -= expr.Const
	}
	cols, vals := collapseTerms(expr.Terms)
	b.rows = append(b.rows, rowEntry{lb: lb, ub: ub, cols: cols, vals: vals})
}

// AddLE adds expr <= rhs.
func (b *Builder) AddLE(expr LinExpr, rhs float64) {
	b.AddRow(-highs.Inf, rhs, expr)
}

// AddGE adds expr >= lhs.
func (b *Builder) AddGE(expr LinExpr, lhs float64) {
	b.AddRow(lhs, highs.Inf, expr)
}

// AddEQ adds expr == rhs.
func (b *Builder) AddEQ(expr LinExpr, rhs float64) {
	b.AddRow(rhs, rhs, expr)
}

// PassToHighs compiles the accumulated model into column-wise CSC arrays and
// passes it to h in Maximize sense with zero initial objective costs.
func (b *Builder) PassToHighs(h *highs.Highs) error {
	numCol := len(b.colLower)
	numRow := len(b.rows)
	if numCol == 0 {
		return fmt.Errorf("milp PassToHighs: empty model (0 columns)")
	}

	colCounts := make([]int32, numCol)
	totalNz := 0
	rowLower := make([]float64, numRow)
	rowUpper := make([]float64, numRow)
	for rIdx, r := range b.rows {
		rowLower[rIdx] = r.lb
		rowUpper[rIdx] = r.ub
		for _, c := range r.cols {
			colCounts[c]++
			totalNz++
		}
	}

	aStart := make([]int32, numCol)
	cur := int32(0)
	for c := 0; c < numCol; c++ {
		aStart[c] = cur
		cur += colCounts[c]
	}

	aIndex := make([]int32, totalNz)
	aValue := make([]float64, totalNz)
	writePos := make([]int32, numCol)
	copy(writePos, aStart)

	for rIdx, r := range b.rows {
		for k, c := range r.cols {
			pos := writePos[c]
			aIndex[pos] = int32(rIdx)
			aValue[pos] = r.vals[k]
			writePos[c] = pos + 1
		}
	}

	colCost := make([]float64, numCol)
	return h.PassMip(
		numCol, numRow, totalNz,
		highs.MatrixFormatColwise, highs.ObjSenseMaximize, 0.0,
		colCost, b.colLower, b.colUpper,
		rowLower, rowUpper,
		aStart, aIndex, aValue,
		b.integrality,
	)
}

// SetObjective updates all column objective coefficients in h to match expr.
func (b *Builder) SetObjective(h *highs.Highs, expr LinExpr) error {
	costs := make([]float64, len(b.colLower))
	for _, t := range expr.Terms {
		if t.Col >= 0 && t.Col < len(costs) {
			costs[t.Col] += t.Coeff
		}
	}
	return h.ChangeColsCostByRange(0, len(costs)-1, costs)
}

// AddConstraintLive appends lb <= expr <= ub directly to a live HiGHS instance.
func (b *Builder) AddConstraintLive(h *highs.Highs, lb, ub float64, expr LinExpr) error {
	if lb > -highs.Inf {
		lb -= expr.Const
	}
	if ub < highs.Inf {
		ub -= expr.Const
	}
	cols, vals := collapseTerms(expr.Terms)
	b.rows = append(b.rows, rowEntry{lb: lb, ub: ub, cols: cols, vals: vals})
	return h.AddRow(lb, ub, cols, vals)
}
