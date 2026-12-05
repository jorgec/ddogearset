package milp

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"goGearset/internal/highs"
	"goGearset/internal/rules"
)

// StageReport captures one tier stage in SolveReport.
type StageReport struct {
	Tier           int     `json:"tier"`
	GoalValue      *float64 `json:"goalValue"`
	Status         string  `json:"status"`
	Proven         bool    `json:"proven"`
	BudgetSeconds  float64 `json:"budgetSeconds"`
	ElapsedSeconds float64 `json:"elapsedSeconds"`
	Folded         []int   `json:"folded"`
}

// ConsolidationReport captures the consolidation stage.
type ConsolidationReport struct {
	Status           string  `json:"status"`
	ElapsedSeconds   float64 `json:"elapsedSeconds"`
	ItemsEquipped    int     `json:"itemsEquipped"`
	DuplicateSources int     `json:"duplicateSources"`
}

// ReconciliationReport captures post-solve deterministic reconciliation.
type ReconciliationReport struct {
	Status         string  `json:"status"`
	ElapsedSeconds float64 `json:"elapsedSeconds"`
}

// SolveReport mirrors python/optimizer.py's tierReport dict.
type SolveReport struct {
	Failed              bool                  `json:"failed,omitempty"`
	Reason              string                `json:"reason,omitempty"`
	Stages              []StageReport         `json:"stages"`
	Consolidation       *ConsolidationReport  `json:"consolidation"`
	Reconciliation      *ReconciliationReport `json:"reconciliation"`
	TotalElapsedSeconds float64               `json:"totalElapsedSeconds"`
	Degraded            bool                  `json:"degraded"`
	Notes               []string              `json:"notes"`
}

// SolveOutcome holds the final solution vector and report.
type SolveOutcome struct {
	Sol    []float64
	Report SolveReport
}

func lockTolerance(v float64) float64 {
	return math.Max(1e-5, math.Abs(v)*1e-6)
}

func lockCheckTolerance(v float64) float64 {
	return lockTolerance(v) + math.Max(LockCheckSlackAbs, math.Abs(v)*LockCheckSlackRel)
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

func stageBudgets(tiers []int, maxSearchTime float64) ([]float64, float64, float64) {
	total := maxSearchTime
	if total <= 0 {
		total = DefaultSearchTime
	}
	total = clamp(total, MinTotalBudget, MaxTotalBudget)
	cons := clamp(ConsolidationShare*total, ConsolidationMin, ConsolidationMax)
	tierBudget := math.Max(0, total-cons)
	if len(tiers) == 0 {
		return nil, cons, total
	}
	shares := make([]float64, len(tiers))
	shareSum := 0.0
	for i, t := range tiers {
		idx := t - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(TierShares) {
			idx = len(TierShares) - 1
		}
		shares[i] = TierShares[idx]
		shareSum += shares[i]
	}
	if shareSum <= 0 {
		shareSum = 1.0
	}
	budgets := make([]float64, len(tiers))
	if tierBudget < StageFloorSeconds*float64(len(tiers)) {
		for i := range tiers {
			budgets[i] = tierBudget / float64(len(tiers))
		}
	} else {
		for i := range tiers {
			s := (shares[i] / shareSum) * tierBudget
			if s < StageFloorSeconds {
				s = StageFloorSeconds
			}
			budgets[i] = s
		}
	}
	return budgets, cons, total
}

func goalUpperBound(m *Model, tier int) float64 {
	if m.PerPointTiers[tier] {
		return math.Max(1.0, m.PerPointTierUB[tier])
	}
	tw := m.Weights[tier]
	magUB := 0.0
	for s, w := range tw {
		if _, ok := m.N[s]; ok {
			magUB += w
		}
	}
	if tier == 4 {
		breadthScale := 1.0
		for _, w := range tw {
			breadthScale += w
		}
		breadthUB := 0.0
		for s := range tw {
			if _, ok := m.Present[s]; ok {
				breadthUB += 1.0
			}
		}
		return breadthScale*breadthUB + magUB
	}
	return magUB
}

func foldObjective(m *Model, pending []int) LinExpr {
	if len(pending) == 1 {
		return m.Goals[pending[0]]
	}
	var out LinExpr
	ubLower := 0.0
	hasTerms := false
	for i := len(pending) - 1; i >= 0; i-- {
		t := pending[i]
		coeff := 1.0
		if hasTerms {
			coeff = math.Max(MFold, ubLower+1.0)
		}
		out.AddExpr(m.Goals[t], coeff)
		ubLower += coeff * goalUpperBound(m, t)
		hasTerms = true
	}
	return out
}

func tiePenalty(m *Model) LinExpr {
	var base LinExpr
	base.AddExpr(m.PenaltyItem, LambdaItemTie)
	base.AddExpr(m.PenaltyDup, LambdaDupTie)
	base.AddExpr(m.PreferenceBonus, -1.0)
	base.AddExpr(m.SoftPenaltyTie, 1.0)
	return base
}

func firstLockViolation(m *Model, sol []float64, locked map[int]float64, lockedStats map[string]float64, lockedFloors map[string]float64) string {
	tiers := make([]int, 0, len(locked))
	for t := range locked {
		tiers = append(tiers, t)
	}
	sort.Ints(tiers)
	for _, t := range tiers {
		v := m.Goals[t].Eval(sol)
		if v < locked[t]-lockCheckTolerance(locked[t]) {
			return fmt.Sprintf("%d", t)
		}
	}
	for stat, lb := range lockedStats {
		if ex, ok := m.StatExprs[stat]; ok {
			if ex.Eval(sol) < lb-lockCheckTolerance(lb) {
				return "tol:" + stat
			}
		}
	}
	for stat, lf := range lockedFloors {
		if col, ok := m.FloorSlack[stat]; ok {
			if sol[col] > lf+lockCheckTolerance(lf) {
				return "floor:" + stat
			}
		}
	}
	return ""
}

func equippedCount(m *Model, sol []float64) int {
	cnt := 0
	for _, col := range m.X {
		if sol[col] > 0.5 {
			cnt++
		}
	}
	return cnt
}

// SolveTiered executes Stage-0 floors, lexicographic tier stages, consolidation,
// and deterministic post-solve reconciliation using HiGHS.
func SolveTiered(m *Model, maxSearchTime float64) (*SolveOutcome, error) {
	h, err := highs.Create()
	if err != nil {
		return nil, err
	}
	defer h.Destroy()

	_ = h.SetBoolOption("output_flag", false)
	if err := m.Builder.PassToHighs(h); err != nil {
		return nil, err
	}

	report := SolveReport{
		Stages: make([]StageReport, 0),
		Notes:  append([]string(nil), m.Notes...),
	}

	tiers := make([]int, 0, len(m.Goals))
	for t := range m.Goals {
		tiers = append(tiers, t)
	}
	sort.Ints(tiers)

	budgets, consBudget, totalBudget := stageBudgets(tiers, maxSearchTime)
	runStart := time.Now()
	carry := 0.0
	var pending []int
	locked := make(map[int]float64)
	lockedStats := make(map[string]float64)
	lockedFloors := make(map[string]float64)
	hasActiveSlacks := len(m.ToleranceByStat) > 0
	for _, sl := range m.TierSlacks {
		if sl > 0 {
			hasActiveSlacks = true
			break
		}
	}
	var bestSol []float64
	numCol := m.Builder.NumCols()

	solveWithBudget := func(obj LinExpr, budgetSec float64) (int, []float64, bool, error) {
		if err := m.Builder.SetObjective(h, obj); err != nil {
			return 0, nil, false, err
		}
		if budgetSec > 0 {
			_ = h.SetDoubleOption("time_limit", budgetSec)
		}
		status, err := h.Run()
		if err != nil {
			return status, nil, false, err
		}
		primalStatus, _ := h.GetIntInfo("primal_solution_status")
		hasIncumbent := primalStatus == 2 // kSolutionStatusFeasible == 2
		if !hasIncumbent && status == highs.ModelStatusOptimal {
			hasIncumbent = true
		}
		var sol []float64
		if hasIncumbent {
			sol = make([]float64, numCol)
			if gErr := h.GetSolution(sol, nil); gErr != nil {
				hasIncumbent = false
				sol = nil
			}
		}
		return status, sol, hasIncumbent, nil
	}

	// Stage 0: minimum floors
	if m.HasFloors && m.FloorGoal != nil {
		stage0Budget := clamp(0.15*totalBudget, 2.0, math.Min(15.0, 0.25*totalBudget))
		var obj0 LinExpr
		obj0.AddExpr(*m.FloorGoal, 1.0)
		obj0.AddExpr(tiePenalty(m), -1.0)
		t0 := time.Now()
		status0, sol0, hasInc0, err := solveWithBudget(obj0, stage0Budget)
		if err != nil {
			return nil, err
		}
		elapsed0 := time.Since(t0).Seconds()
		carry += math.Max(0, stage0Budget-elapsed0)

		st0 := StageReport{
			Tier:           0,
			Status:         "unknown",
			BudgetSeconds:  round2(stage0Budget),
			ElapsedSeconds: round2(elapsed0),
			Folded:         []int{},
		}
		if status0 == highs.ModelStatusInfeasible {
			report.Failed = true
			report.Reason = "Solver could not find a valid combination of gear that satisfies all of your constraints. Try clearing some locked items or reducing requirements."
			return &SolveOutcome{Report: report}, nil
		}
		if hasInc0 {
			st0.Proven = status0 == highs.ModelStatusOptimal
			if st0.Proven {
				st0.Status = "optimal"
			} else {
				st0.Status = "time_limited"
			}
			gv := round6(m.FloorGoal.Eval(sol0))
			st0.GoalValue = &gv
			for stat, col := range m.FloorSlack {
				ach := math.Max(0, sol0[col])
				lockedFloors[stat] = ach
				var lockEx LinExpr
				lockEx.AddTerm(col, 1)
				if err := m.Builder.AddConstraintLive(h, -highs.Inf, ach+lockTolerance(ach), lockEx); err != nil {
					return nil, err
				}
			}
			bestSol = sol0
			report.Stages = append(report.Stages, st0)
		} else {
			st0.Status = "no_incumbent"
			report.Stages = append(report.Stages, st0)
			report.Degraded = true
			report.Notes = append(report.Notes, fmt.Sprintf("Floor pre-stage produced no incumbent within its %.1fs budget; continuing without hard floor locks.", stage0Budget))
		}
	}

	abortStages := false
	for k, tier := range tiers {
		if abortStages {
			break
		}
		pending = append(pending, tier)
		budget := budgets[k] + carry

		tierObj := foldObjective(m, pending)
		tierObj.AddExpr(tiePenalty(m), -1.0)
		maxPending := 0
		for _, pt := range pending {
			if pt > maxPending {
				maxPending = pt
			}
		}
		if hasActiveSlacks {
			for lt := range locked {
				tierObj.AddExpr(m.Goals[lt], 1e-3/math.Max(1.0, goalUpperBound(m, lt)))
			}
		}
		if maxPending >= 2 && len(m.SoftPenaltyTier.Terms) > 0 {
			scale := 1.0
			if m.PerPointTiers[maxPending] {
				scale = math.Max(1.0, goalUpperBound(m, maxPending))
			}
			tierObj.AddExpr(m.SoftPenaltyTier, -scale)
		}

		t0 := time.Now()
		status, sol, hasInc, err := solveWithBudget(tierObj, budget)
		if err != nil {
			return nil, err
		}
		elapsed := time.Since(t0).Seconds()
		carry = math.Max(0, budget-elapsed)

		folded := make([]int, 0, len(pending))
		for _, pt := range pending {
			if pt != tier {
				folded = append(folded, pt)
			}
		}
		st := StageReport{
			Tier:           tier,
			Status:         "unknown",
			BudgetSeconds:  round2(budget),
			ElapsedSeconds: round2(elapsed),
			Folded:         folded,
		}

		if status == highs.ModelStatusInfeasible {
			if k == 0 && bestSol == nil {
				report.Failed = true
				report.Reason = "Solver could not find a valid combination of gear that satisfies all of your constraints. Try clearing some locked items or reducing requirements."
				return &SolveOutcome{Report: report}, nil
			}
			report.Notes = append(report.Notes, fmt.Sprintf("Tier %d stage reported INFEASIBLE despite a feasible incumbent from an earlier stage. Restoring the last-good solution and skipping the remaining tier stages.", tier))
			report.Degraded = true
			st.Status = "infeasible"
			report.Stages = append(report.Stages, st)
			abortStages = true
			continue
		}

		if !hasInc {
			st.Status = "no_incumbent"
			report.Stages = append(report.Stages, st)
			report.Degraded = true
			report.Notes = append(report.Notes, fmt.Sprintf("Tier %d stage produced no incumbent within its %.1fs budget; its goal was folded into the next stage.", tier, budget))
			if k == len(tiers)-1 && bestSol == nil {
				report.Failed = true
				report.Reason = "Solver ran out of time before finding any feasible gearset. Try increasing the search time or relaxing constraints."
				return &SolveOutcome{Report: report}, nil
			}
			continue
		}

		if viol := firstLockViolation(m, sol, locked, lockedStats, lockedFloors); viol != "" {
			report.Notes = append(report.Notes, fmt.Sprintf("Tier %d stage returned a solution violating the tier %s lock; restored the last-good solution.", tier, viol))
			report.Degraded = true
			st.Status = "lock_violation"
			report.Stages = append(report.Stages, st)
			continue
		}

		st.Proven = status == highs.ModelStatusOptimal
		if st.Proven {
			st.Status = "optimal"
		} else {
			st.Status = "time_limited"
		}
		gv := round6(m.Goals[tier].Eval(sol))
		st.GoalValue = &gv

		for _, t := range pending {
			v := m.Goals[t].Eval(sol)
			lb := v
			if slack := m.TierSlacks[t]; slack > 0 {
				lb = math.Max(0, v*(1.0-clamp(slack, 0, 0.5)))
			} else if len(m.ToleranceByStat) > 0 {
				tolDrop := 0.0
				for s, w := range m.Weights[t] {
					if tol := m.ToleranceByStat[s]; tol > 0 {
						if m.PerPointTiers[t] {
							tolDrop += w * tol
						} else if hr := m.Headroom[s]; hr > 1e-9 {
							tolDrop += w * math.Min(1.0, tol/hr)
						}
						if ex, ok := m.StatExprs[s]; ok {
							achS := ex.Eval(sol)
							statLB := math.Max(0, achS-tol)
							lockedStats[s] = statLB
							if err := m.Builder.AddConstraintLive(h, statLB-lockTolerance(statLB), highs.Inf, ex); err != nil {
								return nil, err
							}
						}
					}
				}
				if tolDrop > 0 {
					lb = math.Max(0, v-tolDrop)
				}
			}
			locked[t] = lb
			if err := m.Builder.AddConstraintLive(h, lb-lockTolerance(lb), highs.Inf, m.Goals[t]); err != nil {
				return nil, err
			}
		}
		pending = nil
		bestSol = sol
		report.Stages = append(report.Stages, st)
	}

	if bestSol == nil && len(tiers) > 0 {
		report.Failed = true
		report.Reason = "Solver could not find a valid combination of gear that satisfies all of your constraints. Try clearing some locked items or reducing requirements."
		return &SolveOutcome{Report: report}, nil
	}
	if bestSol == nil {
		// Edge case: 0 tiers (e.g. calculate or empty priorities) -> run one feasibility solve
		status, sol, hasInc, err := solveWithBudget(tiePenalty(m), consBudget)
		if err != nil || !hasInc || status == highs.ModelStatusInfeasible {
			report.Failed = true
			report.Reason = "Solver could not find a valid combination of gear that satisfies all of your constraints."
			return &SolveOutcome{Report: report}, nil
		}
		bestSol = sol
	}

	// Consolidation stage
	preConsItems := equippedCount(m, bestSol)
	consBudget += carry
	var consObj LinExpr
	if m.SwapMode {
		for _, col := range m.SwapVars {
			consObj.AddTerm(col, -10.0)
		}
		consObj.AddExpr(m.PenaltyDup, -LambdaDup)
		consObj.AddExpr(m.FiligreeTie, EpsFil)
		consObj.AddExpr(m.PreferenceBonus, 1.0)
	} else {
		consObj.AddExpr(m.PenaltyItem, -LambdaItem)
		consObj.AddExpr(m.PenaltyDup, -LambdaDup)
		consObj.AddExpr(m.FiligreeTie, EpsFil)
		consObj.AddExpr(m.PreferenceBonus, 1.0)
	}
	consObj.AddExpr(m.SoftPenaltyCons, -1.0)
	consObj.AddExpr(m.EquivTieBonus, 1.0)
	consObj.AddExpr(m.ParityTieBonus, 1.0)
	if hasActiveSlacks {
		for lt := range locked {
			consObj.AddExpr(m.Goals[lt], 1e-3/math.Max(1.0, goalUpperBound(m, lt)))
		}
	}

	t0 := time.Now()
	statusCons, solCons, hasIncCons, err := solveWithBudget(consObj, consBudget)
	if err != nil {
		return nil, err
	}
	consElapsed := time.Since(t0).Seconds()
	consReport := ConsolidationReport{
		Status:         "time_limited",
		ElapsedSeconds: round2(consElapsed),
	}
	if statusCons == highs.ModelStatusOptimal {
		consReport.Status = "optimal"
	}
	okCons := hasIncCons && statusCons != highs.ModelStatusInfeasible
	if okCons && firstLockViolation(m, solCons, locked, lockedStats, lockedFloors) != "" {
		okCons = false
	}
	if okCons && preConsItems > 0 && equippedCount(m, solCons) == 0 {
		report.Notes = append(report.Notes, "Consolidation produced an empty gearset; restored the pre-consolidation solution.")
		report.Degraded = true
		okCons = false
	}
	if okCons {
		bestSol = solCons
	} else {
		consReport.Status = "restored"
	}
	consReport.ItemsEquipped = equippedCount(m, bestSol)
	consReport.DuplicateSources = int(math.Round(m.PenaltyDup.Eval(bestSol)))
	report.Consolidation = &consReport

	// Post-solve deterministic reconciliation
	tRec := time.Now()
	reconcileSolution(m, bestSol)
	report.Reconciliation = &ReconciliationReport{
		Status:         "optimal",
		ElapsedSeconds: round2(time.Since(tRec).Seconds()),
	}
	report.TotalElapsedSeconds = round2(time.Since(runStart).Seconds())

	return &SolveOutcome{Sol: bestSol, Report: report}, nil
}

func reconcileSolution(m *Model, sol []float64) {
	// Round all binary/integer decision variables cleanly
	for _, col := range m.X {
		sol[col] = math.Round(sol[col])
	}
	for _, col := range m.Fw {
		sol[col] = math.Round(sol[col])
	}
	for _, col := range m.Fm {
		sol[col] = math.Round(sol[col])
	}
	for _, col := range m.YLocked {
		sol[col] = math.Round(sol[col])
	}
	for _, col := range m.U {
		sol[col] = math.Round(sol[col])
	}
	for _, col := range m.QAug {
		sol[col] = math.Round(sol[col])
	}
	for _, col := range m.SupVars {
		sol[col] = math.Round(sol[col])
	}
	for _, meta := range m.InlineChoices {
		sol[meta.Col] = math.Round(sol[meta.Col])
	}

	// Recompute w_vars deterministically from SetPiecesExprs
	for wk, wCol := range m.WVars {
		if ex, ok := m.SetPiecesExprs[wk.SetName]; ok {
			if ex.Eval(sol) >= float64(wk.Pieces)-1e-6 {
				sol[wCol] = 1.0
			} else {
				sol[wCol] = 0.0
			}
		} else {
			sol[wCol] = 0.0
		}
	}

	// Recompute d_vars and z / z_nofil
	for k, buckets := range m.DVars {
		best := -1
		for idx, be := range buckets {
			if len(be.SrcCols) == 0 {
				// baseline bucket
				best = idx
				break
			}
			active := false
			for _, sc := range be.SrcCols {
				if sol[sc] > 0.5 {
					active = true
					break
				}
			}
			if active {
				best = idx
				break
			}
		}
		for idx, be := range buckets {
			if idx == best {
				sol[be.DCol] = 1.0
			} else {
				sol[be.DCol] = 0.0
			}
		}
		if zCol, ok := m.Z[k]; ok {
			if best >= 0 {
				sol[zCol] = buckets[best].Val
			} else {
				sol[zCol] = 0.0
			}
		}
	}
	for k, ex := range m.ZExprs {
		if _, isNonStack := m.DVars[k]; isNonStack {
			continue
		}
		if zCol, ok := m.Z[k]; ok {
			sol[zCol] = ex.Eval(sol)
		}
	}
}

type assignedAug struct {
	AugIdx int
	Color  string
}

type equippedSlotInfo struct {
	Slot    string
	ItemIdx int
}

func assignPooledAugments(
	m *Model,
	sol []float64,
	equipped []equippedSlotInfo,
	grantedByItem map[int][]string,
) map[string][]assignedAug {
	lockedForItem := make(map[int][]assignedAug)
	var poolAugIndices []int

	for k, col := range m.YLocked {
		if sol[col] > 0.5 {
			lockedForItem[k.ItemIdx] = append(lockedForItem[k.ItemIdx], assignedAug{AugIdx: k.AugIdx, Color: k.Color})
		}
	}
	for augIdx, col := range m.U {
		if sol[col] > 0.5 {
			if _, isQ := m.QAug[augIdx]; isQ {
				continue
			}
			poolAugIndices = append(poolAugIndices, augIdx)
		}
	}
	var supAugList []int
	qKeys := make([]int, 0, len(m.QAug))
	for aIdx := range m.QAug {
		qKeys = append(qKeys, aIdx)
	}
	sort.Ints(qKeys)
	for _, aIdx := range qKeys {
		cnt := int(math.Round(sol[m.QAug[aIdx]]))
		if cnt <= 0 {
			continue
		}
		if m.Augments[aIdx].SuppressSetBonus {
			for c := 0; c < cnt; c++ {
				supAugList = append(supAugList, aIdx)
			}
		} else {
			for c := 0; c < cnt; c++ {
				poolAugIndices = append(poolAugIndices, aIdx)
			}
		}
	}

	assignedBySlot := make(map[string][]assignedAug, len(equipped))
	remainingBySlot := make(map[string][]string, len(equipped))
	var supSlotList []equippedSlotInfo

	for _, eq := range equipped {
		it := m.Items[eq.ItemIdx]
		remaining := append([]string(nil), it.Augments...)
		locked := lockedForItem[eq.ItemIdx]
		sort.Slice(locked, func(a, b int) bool {
			if locked[a].Color != locked[b].Color {
				return locked[a].Color < locked[b].Color
			}
			if m.Augments[locked[a].AugIdx].Name != m.Augments[locked[b].AugIdx].Name {
				return m.Augments[locked[a].AugIdx].Name < m.Augments[locked[b].AugIdx].Name
			}
			return locked[a].AugIdx < locked[b].AugIdx
		})
		for _, la := range locked {
			assignedBySlot[eq.Slot] = append(assignedBySlot[eq.Slot], la)
			remaining = removeOneStr(remaining, la.Color)
		}
		if grants := grantedByItem[eq.ItemIdx]; len(grants) > 0 {
			remaining = append(remaining, grants...)
		}
		remainingBySlot[eq.Slot] = remaining
		if svCol, ok := m.SupVars[eq.ItemIdx]; ok && sol[svCol] > 0.5 {
			supSlotList = append(supSlotList, eq)
		}
	}

	genericSet := make(map[string]bool, len(GenericAugmentColors))
	for _, c := range GenericAugmentColors {
		genericSet[c] = true
	}

	// Class 2 Raid Set Augments onto supVars items
	if len(supAugList) > 0 && len(supSlotList) > 0 {
		supAdj := make([][]int, len(supAugList))
		for sIdx, aIdx := range supAugList {
			aug := m.Augments[aIdx]
			atypes := aug.Types
			if len(atypes) == 0 && aug.Type != "" {
				atypes = []string{aug.Type}
			}
			var compat []int
			for j, eq := range supSlotList {
				it := m.Items[eq.ItemIdx]
				if m.PreventAugmentMLBump && aug.ML > it.ML {
					continue
				}
				fits := false
				for _, col := range remainingBySlot[eq.Slot] {
					if genericSet[col] && rules.AugmentFitsSlot(atypes, col, aug.Name) {
						fits = true
						break
					}
				}
				if fits {
					compat = append(compat, j)
				}
			}
			sort.Slice(compat, func(a, b int) bool {
				ja, jb := compat[a], compat[b]
				if m.PreventAugmentMLBump {
					ma, mb := m.Items[supSlotList[ja].ItemIdx].ML, m.Items[supSlotList[jb].ItemIdx].ML
					if ma != mb {
						return ma < mb
					}
				}
				return supSlotList[ja].Slot < supSlotList[jb].Slot
			})
			supAdj[sIdx] = compat
		}

		supOrder := make([]int, len(supAugList))
		for i := range supOrder {
			supOrder[i] = i
		}
		sort.Slice(supOrder, func(a, b int) bool {
			sa, sb := supOrder[a], supOrder[b]
			if m.PreventAugmentMLBump {
				ma, mb := m.Augments[supAugList[sa]].ML, m.Augments[supAugList[sb]].ML
				if ma != mb {
					return ma > mb
				}
			}
			if len(supAdj[sa]) != len(supAdj[sb]) {
				return len(supAdj[sa]) < len(supAdj[sb])
			}
			if m.Augments[supAugList[sa]].Name != m.Augments[supAugList[sb]].Name {
				return m.Augments[supAugList[sa]].Name < m.Augments[supAugList[sb]].Name
			}
			return supAugList[sa] < supAugList[sb]
		})

		supMatch := make(map[int]int)
		var kuhnSup func(sIdx int, seen map[int]bool) bool
		kuhnSup = func(sIdx int, seen map[int]bool) bool {
			for _, j := range supAdj[sIdx] {
				if seen[j] {
					continue
				}
				seen[j] = true
				if prev, ok := supMatch[j]; !ok || kuhnSup(prev, seen) {
					supMatch[j] = sIdx
					return true
				}
			}
			return false
		}
		for _, sIdx := range supOrder {
			kuhnSup(sIdx, make(map[int]bool))
		}
		for j, sIdx := range supMatch {
			aIdx := supAugList[sIdx]
			aug := m.Augments[aIdx]
			atypes := aug.Types
			if len(atypes) == 0 && aug.Type != "" {
				atypes = []string{aug.Type}
			}
			slot := supSlotList[j].Slot
			remSorted := append([]string(nil), remainingBySlot[slot]...)
			sort.Slice(remSorted, func(a, b int) bool {
				if remSorted[a] == "Colorless" && remSorted[b] != "Colorless" {
					return true
				}
				if remSorted[b] == "Colorless" && remSorted[a] != "Colorless" {
					return false
				}
				return remSorted[a] < remSorted[b]
			})
			for _, col := range remSorted {
				if genericSet[col] && rules.AugmentFitsSlot(atypes, col, aug.Name) {
					remainingBySlot[slot] = removeOneStr(remainingBySlot[slot], col)
					assignedBySlot[slot] = append(assignedBySlot[slot], assignedAug{AugIdx: aIdx, Color: col})
					break
				}
			}
		}
	}

	// Remaining pooled + Class 1 augments across all free augment sockets
	type socketNode struct {
		Slot   string
		Color  string
		ItemML int
	}
	var sockets []socketNode
	for _, eq := range equipped {
		itML := m.Items[eq.ItemIdx].ML
		for _, col := range remainingBySlot[eq.Slot] {
			sockets = append(sockets, socketNode{Slot: eq.Slot, Color: col, ItemML: itML})
		}
	}

	if len(poolAugIndices) > 0 && len(sockets) > 0 {
		adj := make([][]int, len(poolAugIndices))
		for pIdx, aIdx := range poolAugIndices {
			aug := m.Augments[aIdx]
			atypes := aug.Types
			if len(atypes) == 0 && aug.Type != "" {
				atypes = []string{aug.Type}
			}
			var compat []int
			for j, sk := range sockets {
				if m.PreventAugmentMLBump && aug.ML > sk.ItemML {
					continue
				}
				if rules.AugmentFitsSlot(atypes, sk.Color, aug.Name) {
					compat = append(compat, j)
				}
			}
			sort.Slice(compat, func(a, b int) bool {
				sa, sb := sockets[compat[a]], sockets[compat[b]]
				ca, cb := sa.Color == "Colorless", sb.Color == "Colorless"
				if ca != cb {
					return ca
				}
				if m.PreventAugmentMLBump && sa.ItemML != sb.ItemML {
					return sa.ItemML < sb.ItemML
				}
				if sa.Slot != sb.Slot {
					return sa.Slot < sb.Slot
				}
				return sa.Color < sb.Color
			})
			adj[pIdx] = compat
		}

		pOrder := make([]int, len(poolAugIndices))
		for i := range pOrder {
			pOrder[i] = i
		}
		sort.Slice(pOrder, func(a, b int) bool {
			pa, pb := pOrder[a], pOrder[b]
			if m.PreventAugmentMLBump {
				ma, mb := m.Augments[poolAugIndices[pa]].ML, m.Augments[poolAugIndices[pb]].ML
				if ma != mb {
					return ma > mb
				}
			}
			if len(adj[pa]) != len(adj[pb]) {
				return len(adj[pa]) < len(adj[pb])
			}
			if m.Augments[poolAugIndices[pa]].Name != m.Augments[poolAugIndices[pb]].Name {
				return m.Augments[poolAugIndices[pa]].Name < m.Augments[poolAugIndices[pb]].Name
			}
			return poolAugIndices[pa] < poolAugIndices[pb]
		})

		matchSock := make(map[int]int)
		var kuhn func(pIdx int, seen map[int]bool) bool
		kuhn = func(pIdx int, seen map[int]bool) bool {
			for _, j := range adj[pIdx] {
				if seen[j] {
					continue
				}
				seen[j] = true
				if prev, ok := matchSock[j]; !ok || kuhn(prev, seen) {
					matchSock[j] = pIdx
					return true
				}
			}
			return false
		}
		for _, pIdx := range pOrder {
			kuhn(pIdx, make(map[int]bool))
		}
		for j, pIdx := range matchSock {
			sk := sockets[j]
			assignedBySlot[sk.Slot] = append(assignedBySlot[sk.Slot], assignedAug{
				AugIdx: poolAugIndices[pIdx],
				Color:  sk.Color,
			})
		}
	}

	return assignedBySlot
}

// BuildEvalResult converts a solved Model + solution vector into a rules.EvalResult
// using rules.EvaluateGearset so all stats, slot details, set bonuses, warnings,
// and unmet floors match RecalculateGearset 100%.
func BuildEvalResult(m *Model, sol []float64, report SolveReport) rules.EvalResult {
	var equipped []equippedSlotInfo
	nextRing := 1

	// Deterministic slot ordering
	keys := make([]ItemSlotKey, 0, len(m.X))
	for k, col := range m.X {
		if sol[col] > 0.5 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].Slot != keys[b].Slot {
			return keys[a].Slot < keys[b].Slot
		}
		return keys[a].ItemIdx < keys[b].ItemIdx
	})
	for _, k := range keys {
		outSlot := k.Slot
		if outSlot == "Ring" {
			outSlot = fmt.Sprintf("Ring_%d", nextRing)
			nextRing++
		}
		equipped = append(equipped, equippedSlotInfo{Slot: outSlot, ItemIdx: k.ItemIdx})
	}

	// Collect active inline choices & granted augment sockets
	grantedByItem := make(map[int][]string)
	inlineByItem := make(map[int][]rules.AugmentRecord)
	ikKeys := make([]InlineKey, 0, len(m.InlineChoices))
	for ik := range m.InlineChoices {
		ikKeys = append(ikKeys, ik)
	}
	sort.Slice(ikKeys, func(a, b int) bool {
		if ikKeys[a].ItemIdx != ikKeys[b].ItemIdx {
			return ikKeys[a].ItemIdx < ikKeys[b].ItemIdx
		}
		if ikKeys[a].Pos != ikKeys[b].Pos {
			return ikKeys[a].Pos < ikKeys[b].Pos
		}
		return ikKeys[a].OptIdx < ikKeys[b].OptIdx
	})
	for _, ik := range ikKeys {
		meta := m.InlineChoices[ik]
		if sol[meta.Col] <= 0.5 {
			continue
		}
		if len(meta.Opt.GrantAugments) > 0 {
			grantedByItem[meta.ItemIdx] = append(grantedByItem[meta.ItemIdx], meta.Opt.GrantAugments...)
		}
		inlineByItem[meta.ItemIdx] = append(inlineByItem[meta.ItemIdx], rules.AugmentRecord{
			Name:     meta.Opt.Name,
			Type:     meta.SlotType,
			Types:    []string{meta.SlotType},
			Buffs:    meta.Opt.Buffs,
			Sets:     meta.Opt.Sets,
			IsInline: true,
			ML:       meta.Opt.ML,
		})
	}

	assignedAugs := assignPooledAugments(m, sol, equipped, grantedByItem)

	equippedSlots := make([]rules.EquippedSlot, len(equipped))
	augsBySlot := make(map[string][]rules.AugmentRecord, len(equipped))
	for idx, eq := range equipped {
		it := m.Items[eq.ItemIdx]
		equippedSlots[idx] = rules.EquippedSlot{Slot: eq.Slot, Item: it.ItemRecord}
		var slotAugs []rules.AugmentRecord
		for _, aa := range assignedAugs[eq.Slot] {
			aRec := m.Augments[aa.AugIdx]
			aRec.Type = aa.Color
			slotAugs = append(slotAugs, aRec)
		}
		if inl := inlineByItem[eq.ItemIdx]; len(inl) > 0 {
			slotAugs = append(slotAugs, inl...)
		}
		if len(slotAugs) > 0 {
			augsBySlot[eq.Slot] = slotAugs
		}
	}

	var wFils, aFils []rules.FiligreeRecord
	for idx, col := range m.Fw {
		if sol[col] > 0.5 {
			wFils = append(wFils, m.Filigrees[idx])
		}
	}
	for idx, col := range m.Fm {
		if sol[col] > 0.5 {
			aFils = append(aFils, m.Filigrees[idx])
		}
	}
	sort.Slice(wFils, func(a, b int) bool { return wFils[a].Name < wFils[b].Name })
	sort.Slice(aFils, func(a, b int) bool { return aFils[a].Name < aFils[b].Name })

	ev := rules.EvaluateGearset(
		equippedSlots,
		augsBySlot,
		wFils,
		aFils,
		m.Sets,
		m.Entries,
		nil,
		m.BaselineBonuses,
	)
	ev.TierScores = make(map[string]float64, len(m.Goals))
	for t, gEx := range m.Goals {
		ev.TierScores[fmt.Sprintf("%d", t)] = round6(gEx.Eval(sol))
	}
	// Compute leftover free augment sockets per color across equipped items
	freeAugs := make(map[string]int)
	for _, eq := range equipped {
		it := m.Items[eq.ItemIdx]
		counts := make(map[string]int)
		for _, c := range it.Augments {
			counts[c]++
		}
		for _, g := range grantedByItem[eq.ItemIdx] {
			counts[g]++
		}
		for _, aa := range assignedAugs[eq.Slot] {
			if counts[aa.Color] > 0 {
				counts[aa.Color]--
			}
		}
		for c, rem := range counts {
			if rem > 0 {
				freeAugs[c] += rem
			}
		}
	}
	if len(freeAugs) > 0 {
		ev.FreeAugmentSlots = freeAugs
	}
	if len(ev.ActiveSets) > 0 {
		eqSet := make(map[string]bool, len(ev.GearSet))
		for _, nm := range ev.GearSet {
			eqSet[nm] = true
		}
		activeSetNames := make(map[string]bool, len(ev.ActiveSets))
		for _, as := range ev.ActiveSets {
			name := as
			if idx := strings.LastIndex(as, " ("); idx > 0 && strings.HasSuffix(as, "-piece)") {
				name = as[:idx]
			}
			activeSetNames[name] = true
		}
		equiv := make(map[string][]string)
		seenMember := make(map[string]map[string]bool)
		for _, it := range m.Items {
			if eqSet[it.Name] {
				continue
			}
			for _, sn := range it.Sets {
				if !activeSetNames[sn] {
					continue
				}
				if seenMember[sn] == nil {
					seenMember[sn] = make(map[string]bool)
				}
				if seenMember[sn][it.Name] {
					continue
				}
				seenMember[sn][it.Name] = true
				slotLbl := strings.Join(it.Slots, "/")
				if slotLbl != "" {
					equiv[sn] = append(equiv[sn], fmt.Sprintf("%s (%s)", it.Name, slotLbl))
				} else {
					equiv[sn] = append(equiv[sn], it.Name)
				}
			}
		}
		for sn := range equiv {
			sort.Strings(equiv[sn])
		}
		if len(equiv) > 0 {
			ev.EquivalentSetMembers = equiv
		}
	}
	stagesIface := make([]interface{}, len(report.Stages))
	for i, st := range report.Stages {
		stagesIface[i] = st
	}
	ev.TierReport = &rules.EvalTierReport{
		Stages:        stagesIface,
		Consolidation: report.Consolidation,
		Degraded:      report.Degraded,
		Notes:         report.Notes,
	}
	return ev
}

func removeOneStr(slice []string, target string) []string {
	for i, s := range slice {
		if s == target {
			out := make([]string, 0, len(slice)-1)
			out = append(out, slice[:i]...)
			out = append(out, slice[i+1:]...)
			return out
		}
	}
	return slice
}
