package milp

import (
	"goGearset/internal/rules"
)

const (
	WeightFloor = 1e-4
	UBFloor     = 1e-6
	MTier4      = 2.0
	MFold       = 4.0

	LambdaItemTie = 1e-6
	LambdaDupTie  = 1e-7

	LambdaItem = 1.0
	LambdaDup  = 0.1
	EpsFil     = 1e-3

	EpsSetPref      = 1e-6
	EpsSunMoonPref  = 1e-6
	EpsCarryForward = 5e-6

	MinTotalBudget     = 10.0
	MaxTotalBudget     = 1800.0
	DefaultSearchTime  = 60.0
	ConsolidationShare = 0.15
	ConsolidationMin   = 5.0
	ConsolidationMax   = 30.0
	StageFloorSeconds  = 5.0

	LockCheckSlackAbs = 1e-6
	LockCheckSlackRel = 1e-9

	MaxWeaponFiligrees   = 10
	MaxArtifactFiligrees = 5
)

var TierShares = []float64{0.35, 0.25, 0.18, 0.12, 0.10}

var WeaponTier4Baselines = map[string]float64{
	"critical multiplier":   3.0,
	"critical threat range": 2.0,
	"weapon damage":         1.0 + 1e-6,
}

var GenericAugmentColors = []string{
	"Colorless", "Blue", "Green", "Orange", "Purple", "Red", "Yellow",
}

// ItemSlotKey identifies an item-to-slot assignment binary variable x[i, slot].
type ItemSlotKey struct {
	ItemIdx int
	Slot    string
}

// AugLockKey identifies a pre-filled augment assignment y_locked[augIdx, itemIdx, color].
type AugLockKey struct {
	AugIdx  int
	ItemIdx int
	Color   string
}

// InlineKey identifies an inline craftable option variable inl[itemIdx, pos, optIdx].
type InlineKey struct {
	ItemIdx int
	Pos     int
	OptIdx  int
}

// InlineMeta stores metadata for an inline craftable option variable.
type InlineMeta struct {
	Col      int
	ItemIdx  int
	SlotType string
	Opt      rules.InlineOption
}

// StatBTKey pairs (Stat, BonusType).
type StatBTKey struct {
	Stat      string
	BonusType string
}

// SetTierKey pairs (SetName, Pieces).
type SetTierKey struct {
	SetName string
	Pieces  int
}

// SourceOrigin classifies a stat source for z_nofil, UB, and P_dup.
type SourceOrigin string

const (
	OriginItem     SourceOrigin = "item"
	OriginAugment  SourceOrigin = "augment"
	OriginFiligree SourceOrigin = "filigree"
	OriginSet      SourceOrigin = "set"
	OriginBaseline SourceOrigin = "baseline"
)

// SourceEntry is one candidate contributor to (stat, bonus_type).
type SourceEntry struct {
	Val        float64
	Col        int
	SourceName string
	Origin     SourceOrigin
	Slot       string
	AugKey     string
	FilBase    string
}

// BucketEntry represents one continuous d_var bucket for a non-stacking (stat, bonus_type).
type BucketEntry struct {
	DCol    int
	SrcCols []int
	Val     float64
	IsFixed bool
}

// SwapConfig configures Swap-Set optimization mode.
type SwapConfig struct {
	BaseEquipped      map[string]string
	BaseFiligrees     map[string][]string
	AllowedSwapSlots  []string
	MaxSwappedSlots   int
	PreserveCoreSets  bool
	CoreSetTiers      []SetTierKey
}

// CreateModelOptions configures BuildModel.
type CreateModelOptions struct {
	Items                  []rules.SolveItem
	Sets                   map[string]map[int][]rules.Buff
	Augments               []rules.AugmentRecord
	Filigrees              []rules.FiligreeRecord
	Entries                []rules.PriorityEntry
	ArtSlots               *int
	WeaponSlots            *int
	RequiredSlots          []string
	RaidItemLimit          *int
	RareItemLimit          *int
	RaidAugmentPolicy      string
	PreEquipped            map[string]string
	PreFilledAugments      map[string]interface{}
	PreFilledFiligrees     map[string][]string
	Weapon1EligibleTypes   []string
	Weapon2EligibleTypes   []string
	RequireWeapon2         bool
	MaximizeColorlessFirst bool
	GearPreference         string
	MinKeepK               int
	PreserveParadigms      bool
	BaselineBonuses        []rules.BaselineBonus
	EnableSetAugments      bool
	EnableInlineAugments   bool
	MaxASF                 *int
	PreventAugmentMLBump   bool
	OwnedNames             []string // nil => no owned filter
	OwnedPreferenceMode    string   // "all" | "prefer" | "strict"
	UnownedItemPenalty     float64
	RaidItemPenalty        float64
	SwapConfig             *SwapConfig
	CarryForwardItems      []string
	PreferCarryForward     bool
	BonusEquivalenceRules  []rules.BonusEquivalenceRule
	TierSlacks             map[int]float64
	ReservedAugmentSlots   map[string]int
}

// Model holds the compiled MILP builder and variable mappings for solving and reconciliation.
type Model struct {
	Builder *Builder

	X               map[ItemSlotKey]int
	XByItem         map[int][]ItemSlotKey
	YLocked         map[AugLockKey]int
	U               map[int]int
	QAug            map[int]int
	SupVars         map[int]int
	SupCols         map[string]int
	InlineChoices   map[InlineKey]InlineMeta
	Fw              map[int]int
	Fm              map[int]int
	WVars           map[SetTierKey]int
	SetPiecesExprs  map[string]LinExpr
	Z               map[StatBTKey]int
	ZNofil          map[StatBTKey]int
	ZExprs          map[StatBTKey]LinExpr
	ZConst          map[StatBTKey]float64
	DVars           map[StatBTKey][]BucketEntry
	DNVars          map[StatBTKey][]BucketEntry
	N               map[string]int
	Present         map[string]int
	Goals           map[int]LinExpr
	PenaltyItem     LinExpr
	PenaltyDup      LinExpr
	FiligreeTie     LinExpr
	PreferenceBonus LinExpr
	FloorGoal       *LinExpr
	FloorSlack      map[string]int
	FloorTargets    map[string]float64
	HasFloors       bool
	SoftPenaltyTie  LinExpr
	SoftPenaltyTier LinExpr
	SoftPenaltyCons LinExpr
	SwapVars        map[string]int
	SwapMode        bool

	UpperBounds      map[string]float64
	UpperBoundsAll   map[string]float64
	UpperBoundsNofil map[string]float64
	Weights          map[int]map[string]float64
	Unmatched        []string
	Notes            []string

	Items                []rules.SolveItem
	Sets                 map[string]map[int][]rules.Buff
	Augments             []rules.AugmentRecord
	Filigrees            []rules.FiligreeRecord
	RequiredSlots        []string
	Entries              []rules.PriorityEntry
	TierOf               map[string]int
	Caps                 map[string]float64
	Sources              map[StatBTKey][]SourceEntry
	PreEquippedIndices   map[int]bool
	LockedSupItems       map[int]bool
	BaselineBonuses      []rules.BaselineBonus
	BaselineByStatBT     map[StatBTKey]float64
	BaselineTotals       map[string]float64
	Headroom             map[string]float64
	PreventAugmentMLBump bool
	CompatAugSets        map[string]map[int]bool
	LockedItemColorUsed  map[int]map[string]int
	PinnedInlineChoices  map[InlineKey]string

	EquivTieBonus   LinExpr
	ParityTieBonus  LinExpr
	PerPointTiers   map[int]bool
	PerPointTierUB  map[int]float64
	TierSlacks      map[int]float64
	StatExprs       map[string]LinExpr
	ToleranceByStat map[string]float64
}
