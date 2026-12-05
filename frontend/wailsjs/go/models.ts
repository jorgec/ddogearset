export namespace appdb {
	
	export class AccountContentPrefs {
	    mode: string;
	    packOwned: Record<string, boolean>;
	
	    static createFrom(source: any = {}) {
	        return new AccountContentPrefs(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.packOwned = source["packOwned"];
	    }
	}
	export class BuildSummary {
	    uuid: string;
	    name: string;
	    buildType: string;
	    weaponStyle: string;
	    maxLevel: number;
	    createdAt: string;
	    updatedAt: string;
	    importedFrom?: string;
	    slotCount: number;
	    orphanCount: number;
	
	    static createFrom(source: any = {}) {
	        return new BuildSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.uuid = source["uuid"];
	        this.name = source["name"];
	        this.buildType = source["buildType"];
	        this.weaponStyle = source["weaponStyle"];
	        this.maxLevel = source["maxLevel"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	        this.importedFrom = source["importedFrom"];
	        this.slotCount = source["slotCount"];
	        this.orphanCount = source["orphanCount"];
	    }
	}
	export class Orphan {
	    kind: string;
	    slot?: string;
	    name: string;
	    detail?: string;
	
	    static createFrom(source: any = {}) {
	        return new Orphan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.slot = source["slot"];
	        this.name = source["name"];
	        this.detail = source["detail"];
	    }
	}
	export class ImportOutcome {
	    sourceFile: string;
	    buildUuid: string;
	    buildName: string;
	    status: string;
	    orphans?: Orphan[];
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new ImportOutcome(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sourceFile = source["sourceFile"];
	        this.buildUuid = source["buildUuid"];
	        this.buildName = source["buildName"];
	        this.status = source["status"];
	        this.orphans = this.convertValues(source["orphans"], Orphan);
	        this.error = source["error"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class RunDetail {
	    runUuid: string;
	    realizedStats: Record<string, number>;
	    otherStats: Record<string, number>;
	    activeSets: string[];
	    warnings: any[];
	
	    static createFrom(source: any = {}) {
	        return new RunDetail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.runUuid = source["runUuid"];
	        this.realizedStats = source["realizedStats"];
	        this.otherStats = source["otherStats"];
	        this.activeSets = source["activeSets"];
	        this.warnings = source["warnings"];
	    }
	}
	export class RunRecord {
	    uuid: string;
	    buildUuid: string;
	    mode: string;
	    ranAt: string;
	    appVersion: string;
	    catalogCommit?: string;
	    seconds: number;
	    succeeded: boolean;
	    errorMessage?: string;
	
	    static createFrom(source: any = {}) {
	        return new RunRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.uuid = source["uuid"];
	        this.buildUuid = source["buildUuid"];
	        this.mode = source["mode"];
	        this.ranAt = source["ranAt"];
	        this.appVersion = source["appVersion"];
	        this.catalogCommit = source["catalogCommit"];
	        this.seconds = source["seconds"];
	        this.succeeded = source["succeeded"];
	        this.errorMessage = source["errorMessage"];
	    }
	}

}

export namespace main {
	
	export class AugmentAssignment {
	    color: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new AugmentAssignment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.color = source["color"];
	        this.name = source["name"];
	    }
	}
	export class AlternativeItem {
	    rank: number;
	    itemName: string;
	    slot: string;
	    ml: number;
	    isRaid: boolean;
	    isRare?: boolean;
	    rareSource?: string;
	    isMinor: boolean;
	    tierScores: Record<string, number>;
	    objectiveScore: number;
	    statDeltas: Record<string, number>;
	    augments: AugmentAssignment[];
	    relocatedAugments?: Record<string, any>;
	    filigrees: Record<string, string[]>;
	
	    static createFrom(source: any = {}) {
	        return new AlternativeItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.rank = source["rank"];
	        this.itemName = source["itemName"];
	        this.slot = source["slot"];
	        this.ml = source["ml"];
	        this.isRaid = source["isRaid"];
	        this.isRare = source["isRare"];
	        this.rareSource = source["rareSource"];
	        this.isMinor = source["isMinor"];
	        this.tierScores = source["tierScores"];
	        this.objectiveScore = source["objectiveScore"];
	        this.statDeltas = source["statDeltas"];
	        this.augments = this.convertValues(source["augments"], AugmentAssignment);
	        this.relocatedAugments = source["relocatedAugments"];
	        this.filigrees = source["filigrees"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class BonusEquivalenceRule {
	    stat: string;
	    bonus_type: string;
	    min_val: number;
	    max_val: number;
	
	    static createFrom(source: any = {}) {
	        return new BonusEquivalenceRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stat = source["stat"];
	        this.bonus_type = source["bonus_type"];
	        this.min_val = source["min_val"];
	        this.max_val = source["max_val"];
	    }
	}
	export class BaselineBonus {
	    stat: string;
	    bonus_type: string;
	    value: number;
	    source?: string;
	
	    static createFrom(source: any = {}) {
	        return new BaselineBonus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stat = source["stat"];
	        this.bonus_type = source["bonus_type"];
	        this.value = source["value"];
	        this.source = source["source"];
	    }
	}
	export class RaidSelectionRule {
	    mode: string;
	    items?: string[];
	
	    static createFrom(source: any = {}) {
	        return new RaidSelectionRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.items = source["items"];
	    }
	}
	export class StatPriorityEntry {
	    stat: string;
	    tier?: number;
	    cap?: number;
	    min_floor?: number;
	    sub_selections?: string[];
	    weight?: number;
	    weight_unit?: string;
	    tolerance?: number;
	    parity?: string;
	    base_score?: number;
	    value?: number;
	
	    static createFrom(source: any = {}) {
	        return new StatPriorityEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stat = source["stat"];
	        this.tier = source["tier"];
	        this.cap = source["cap"];
	        this.min_floor = source["min_floor"];
	        this.sub_selections = source["sub_selections"];
	        this.weight = source["weight"];
	        this.weight_unit = source["weight_unit"];
	        this.tolerance = source["tolerance"];
	        this.parity = source["parity"];
	        this.base_score = source["base_score"];
	        this.value = source["value"];
	    }
	}
	export class AlternativesPayload {
	    gearset_name: string;
	    max_level: number;
	    build_type: string;
	    weapon_style: string;
	    swashbuckling: boolean;
	    offhand_style: string;
	    weapon_damage_type?: string;
	    weapon_type?: string;
	    caster_restrict_weapon_families: boolean;
	    caster_spellpowers: string[];
	    caster_schools: string[];
	    stat_priorities: StatPriorityEntry[];
	    armor_restriction: string;
	    reserved_minor_artifact_slot: string;
	    minor_artifact_filigree_slots: number;
	    weapon_filigree_slots?: number;
	    exclude_gem_of_many_facets: boolean;
	    exclude_rare_items: boolean;
	    runearm_use: boolean;
	    excluded_packs: string[];
	    excluded_items?: string[];
	    owned_item_names?: string[];
	    raid_item_limit: number;
	    rare_item_limit?: number;
	    raid_augment_policy?: string;
	    rare_augment_policy?: string;
	    is_dino_artifact: boolean;
	    output_filename: string;
	    pre_equipped: Record<string, string>;
	    pre_filled_augments: Record<string, any>;
	    pre_filled_filigrees: Record<string, string[]>;
	    checklist_owned?: Record<string, boolean>;
	    calculate_only: boolean;
	    maximize_colorless_first?: boolean;
	    gear_preference?: string;
	    max_search_time?: number;
	    mode?: string;
	    top_k?: number;
	    diversity_min_diff?: number;
	    compare_paradigms?: boolean;
	    raid_selections?: Record<string, RaidSelectionRule>;
	    armor_restrictions?: string[];
	    max_asf?: number;
	    min_max_dex?: number;
	    require_centered?: boolean;
	    owned_preference_mode?: string;
	    unowned_item_penalty?: number;
	    raid_item_penalty?: number;
	    enable_set_augments?: boolean;
	    enable_inline_augments?: boolean;
	    prevent_augment_ml_bump?: boolean;
	    baseline_bonuses?: BaselineBonus[];
	    bonus_equivalence_rules?: BonusEquivalenceRule[];
	    tier_slacks?: Record<number, number>;
	    reserved_augment_slots?: Record<string, number>;
	    enable_cross_slot_aug_repack?: boolean;
	    target_slot: string;
	    current_item: string;
	    equipped_items: Record<string, string>;
	    count: number;
	
	    static createFrom(source: any = {}) {
	        return new AlternativesPayload(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.gearset_name = source["gearset_name"];
	        this.max_level = source["max_level"];
	        this.build_type = source["build_type"];
	        this.weapon_style = source["weapon_style"];
	        this.swashbuckling = source["swashbuckling"];
	        this.offhand_style = source["offhand_style"];
	        this.weapon_damage_type = source["weapon_damage_type"];
	        this.weapon_type = source["weapon_type"];
	        this.caster_restrict_weapon_families = source["caster_restrict_weapon_families"];
	        this.caster_spellpowers = source["caster_spellpowers"];
	        this.caster_schools = source["caster_schools"];
	        this.stat_priorities = this.convertValues(source["stat_priorities"], StatPriorityEntry);
	        this.armor_restriction = source["armor_restriction"];
	        this.reserved_minor_artifact_slot = source["reserved_minor_artifact_slot"];
	        this.minor_artifact_filigree_slots = source["minor_artifact_filigree_slots"];
	        this.weapon_filigree_slots = source["weapon_filigree_slots"];
	        this.exclude_gem_of_many_facets = source["exclude_gem_of_many_facets"];
	        this.exclude_rare_items = source["exclude_rare_items"];
	        this.runearm_use = source["runearm_use"];
	        this.excluded_packs = source["excluded_packs"];
	        this.excluded_items = source["excluded_items"];
	        this.owned_item_names = source["owned_item_names"];
	        this.raid_item_limit = source["raid_item_limit"];
	        this.rare_item_limit = source["rare_item_limit"];
	        this.raid_augment_policy = source["raid_augment_policy"];
	        this.rare_augment_policy = source["rare_augment_policy"];
	        this.is_dino_artifact = source["is_dino_artifact"];
	        this.output_filename = source["output_filename"];
	        this.pre_equipped = source["pre_equipped"];
	        this.pre_filled_augments = source["pre_filled_augments"];
	        this.pre_filled_filigrees = source["pre_filled_filigrees"];
	        this.checklist_owned = source["checklist_owned"];
	        this.calculate_only = source["calculate_only"];
	        this.maximize_colorless_first = source["maximize_colorless_first"];
	        this.gear_preference = source["gear_preference"];
	        this.max_search_time = source["max_search_time"];
	        this.mode = source["mode"];
	        this.top_k = source["top_k"];
	        this.diversity_min_diff = source["diversity_min_diff"];
	        this.compare_paradigms = source["compare_paradigms"];
	        this.raid_selections = this.convertValues(source["raid_selections"], RaidSelectionRule, true);
	        this.armor_restrictions = source["armor_restrictions"];
	        this.max_asf = source["max_asf"];
	        this.min_max_dex = source["min_max_dex"];
	        this.require_centered = source["require_centered"];
	        this.owned_preference_mode = source["owned_preference_mode"];
	        this.unowned_item_penalty = source["unowned_item_penalty"];
	        this.raid_item_penalty = source["raid_item_penalty"];
	        this.enable_set_augments = source["enable_set_augments"];
	        this.enable_inline_augments = source["enable_inline_augments"];
	        this.prevent_augment_ml_bump = source["prevent_augment_ml_bump"];
	        this.baseline_bonuses = this.convertValues(source["baseline_bonuses"], BaselineBonus);
	        this.bonus_equivalence_rules = this.convertValues(source["bonus_equivalence_rules"], BonusEquivalenceRule);
	        this.tier_slacks = source["tier_slacks"];
	        this.reserved_augment_slots = source["reserved_augment_slots"];
	        this.enable_cross_slot_aug_repack = source["enable_cross_slot_aug_repack"];
	        this.target_slot = source["target_slot"];
	        this.current_item = source["current_item"];
	        this.equipped_items = source["equipped_items"];
	        this.count = source["count"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class AlternativesResult {
	    success: boolean;
	    slot: string;
	    baselineTierScores: Record<string, number>;
	    alternatives: AlternativeItem[];
	    warnings?: string[];
	    errorMessage?: string;
	
	    static createFrom(source: any = {}) {
	        return new AlternativesResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.slot = source["slot"];
	        this.baselineTierScores = source["baselineTierScores"];
	        this.alternatives = this.convertValues(source["alternatives"], AlternativeItem);
	        this.warnings = source["warnings"];
	        this.errorMessage = source["errorMessage"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	
	export class CatalogPackInfo {
	    name: string;
	    itemCount: number;
	    isExpansion: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CatalogPackInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.itemCount = source["itemCount"];
	        this.isExpansion = source["isExpansion"];
	    }
	}
	export class CatalogRaidItem {
	    name: string;
	    minLevel: number;
	    slots: string[];
	    isMinor: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CatalogRaidItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.minLevel = source["minLevel"];
	        this.slots = source["slots"];
	        this.isMinor = source["isMinor"];
	    }
	}
	export class CatalogRaidGroup {
	    name: string;
	    adventurePack: string;
	    minLevel: number;
	    maxLevel: number;
	    items: CatalogRaidItem[];
	
	    static createFrom(source: any = {}) {
	        return new CatalogRaidGroup(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.adventurePack = source["adventurePack"];
	        this.minLevel = source["minLevel"];
	        this.maxLevel = source["maxLevel"];
	        this.items = this.convertValues(source["items"], CatalogRaidItem);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class CatalogStatus {
	    source: string;
	    catalogVersion: number;
	    ddobuilderVersion: string;
	    ddobuilderCommit: string;
	    builtAt: string;
	    registryLineageId: string;
	    customSourceDir?: string;
	    activePath: string;
	    itemCount: number;
	    augmentCount: number;
	    filigreeCount: number;
	    setCount: number;
	    packCount: number;
	    raidCount: number;
	
	    static createFrom(source: any = {}) {
	        return new CatalogStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.source = source["source"];
	        this.catalogVersion = source["catalogVersion"];
	        this.ddobuilderVersion = source["ddobuilderVersion"];
	        this.ddobuilderCommit = source["ddobuilderCommit"];
	        this.builtAt = source["builtAt"];
	        this.registryLineageId = source["registryLineageId"];
	        this.customSourceDir = source["customSourceDir"];
	        this.activePath = source["activePath"];
	        this.itemCount = source["itemCount"];
	        this.augmentCount = source["augmentCount"];
	        this.filigreeCount = source["filigreeCount"];
	        this.setCount = source["setCount"];
	        this.packCount = source["packCount"];
	        this.raidCount = source["raidCount"];
	    }
	}
	export class CatalogUpdateCheck {
	    available: boolean;
	    compatible: boolean;
	    currentVersion: number;
	    latestVersion: number;
	    latestDdoVersion: string;
	    latestCommit: string;
	    reason?: string;
	    downloadUrl?: string;
	
	    static createFrom(source: any = {}) {
	        return new CatalogUpdateCheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.available = source["available"];
	        this.compatible = source["compatible"];
	        this.currentVersion = source["currentVersion"];
	        this.latestVersion = source["latestVersion"];
	        this.latestDdoVersion = source["latestDdoVersion"];
	        this.latestCommit = source["latestCommit"];
	        this.reason = source["reason"];
	        this.downloadUrl = source["downloadUrl"];
	    }
	}
	export class ConsolidationReport {
	    status: string;
	    elapsedSeconds: number;
	    itemsEquipped: number;
	    duplicateSources: number;
	
	    static createFrom(source: any = {}) {
	        return new ConsolidationReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.elapsedSeconds = source["elapsedSeconds"];
	        this.itemsEquipped = source["itemsEquipped"];
	        this.duplicateSources = source["duplicateSources"];
	    }
	}
	export class DDOBuildExportResult {
	    success: boolean;
	    errorMessage?: string;
	    filePath?: string;
	    clipboardText?: string;
	    slotCount: number;
	    warnings?: string[];
	
	    static createFrom(source: any = {}) {
	        return new DDOBuildExportResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.errorMessage = source["errorMessage"];
	        this.filePath = source["filePath"];
	        this.clipboardText = source["clipboardText"];
	        this.slotCount = source["slotCount"];
	        this.warnings = source["warnings"];
	    }
	}
	export class DDOBuildGearEntry {
	    lifeIndex: number;
	    lifeName: string;
	    race: string;
	    alignment: string;
	    buildIndex: number;
	    level: number;
	    clampedLevel: number;
	    classes: string[];
	    classSummary: string;
	    gearsetName: string;
	    isActiveGear: boolean;
	    equipped: Record<string, string>;
	    augments: Record<string, any>;
	    filigrees: Record<string, string[]>;
	    slotCount: number;
	    matchedCatalogCount: number;
	    unmatchedItems?: string[];
	    minorArtifactSlot?: string;
	    minorArtifactFiligreeSlots: number;
	    inferredBuildType: string;
	    inferredWeaponStyle: string;
	    inferredOffhandStyle: string;
	    inferredArmorRestrictions?: string[];
	    inferredMaxAsf?: number;
	    inferredRequireCentered: boolean;
	    inferredRunearmUse: boolean;
	    inferredNotes?: string[];
	
	    static createFrom(source: any = {}) {
	        return new DDOBuildGearEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.lifeIndex = source["lifeIndex"];
	        this.lifeName = source["lifeName"];
	        this.race = source["race"];
	        this.alignment = source["alignment"];
	        this.buildIndex = source["buildIndex"];
	        this.level = source["level"];
	        this.clampedLevel = source["clampedLevel"];
	        this.classes = source["classes"];
	        this.classSummary = source["classSummary"];
	        this.gearsetName = source["gearsetName"];
	        this.isActiveGear = source["isActiveGear"];
	        this.equipped = source["equipped"];
	        this.augments = source["augments"];
	        this.filigrees = source["filigrees"];
	        this.slotCount = source["slotCount"];
	        this.matchedCatalogCount = source["matchedCatalogCount"];
	        this.unmatchedItems = source["unmatchedItems"];
	        this.minorArtifactSlot = source["minorArtifactSlot"];
	        this.minorArtifactFiligreeSlots = source["minorArtifactFiligreeSlots"];
	        this.inferredBuildType = source["inferredBuildType"];
	        this.inferredWeaponStyle = source["inferredWeaponStyle"];
	        this.inferredOffhandStyle = source["inferredOffhandStyle"];
	        this.inferredArmorRestrictions = source["inferredArmorRestrictions"];
	        this.inferredMaxAsf = source["inferredMaxAsf"];
	        this.inferredRequireCentered = source["inferredRequireCentered"];
	        this.inferredRunearmUse = source["inferredRunearmUse"];
	        this.inferredNotes = source["inferredNotes"];
	    }
	}
	export class DDOBuildInspection {
	    success: boolean;
	    errorMessage?: string;
	    filePath?: string;
	    fileName?: string;
	    builds: DDOBuildGearEntry[];
	    defaultIndex: number;
	    suggestedBaselines?: BaselineBonus[];
	    warnings?: string[];
	
	    static createFrom(source: any = {}) {
	        return new DDOBuildInspection(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.errorMessage = source["errorMessage"];
	        this.filePath = source["filePath"];
	        this.fileName = source["fileName"];
	        this.builds = this.convertValues(source["builds"], DDOBuildGearEntry);
	        this.defaultIndex = source["defaultIndex"];
	        this.suggestedBaselines = this.convertValues(source["suggestedBaselines"], BaselineBonus);
	        this.warnings = source["warnings"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class OptimizationPayload {
	    gearset_name: string;
	    max_level: number;
	    build_type: string;
	    weapon_style: string;
	    swashbuckling: boolean;
	    offhand_style: string;
	    weapon_damage_type?: string;
	    weapon_type?: string;
	    caster_restrict_weapon_families: boolean;
	    caster_spellpowers: string[];
	    caster_schools: string[];
	    stat_priorities: StatPriorityEntry[];
	    armor_restriction: string;
	    reserved_minor_artifact_slot: string;
	    minor_artifact_filigree_slots: number;
	    weapon_filigree_slots?: number;
	    exclude_gem_of_many_facets: boolean;
	    exclude_rare_items: boolean;
	    runearm_use: boolean;
	    excluded_packs: string[];
	    excluded_items?: string[];
	    owned_item_names?: string[];
	    raid_item_limit: number;
	    rare_item_limit?: number;
	    raid_augment_policy?: string;
	    rare_augment_policy?: string;
	    is_dino_artifact: boolean;
	    output_filename: string;
	    pre_equipped: Record<string, string>;
	    pre_filled_augments: Record<string, any>;
	    pre_filled_filigrees: Record<string, string[]>;
	    checklist_owned?: Record<string, boolean>;
	    calculate_only: boolean;
	    maximize_colorless_first?: boolean;
	    gear_preference?: string;
	    max_search_time?: number;
	    mode?: string;
	    top_k?: number;
	    diversity_min_diff?: number;
	    compare_paradigms?: boolean;
	    raid_selections?: Record<string, RaidSelectionRule>;
	    armor_restrictions?: string[];
	    max_asf?: number;
	    min_max_dex?: number;
	    require_centered?: boolean;
	    owned_preference_mode?: string;
	    unowned_item_penalty?: number;
	    raid_item_penalty?: number;
	    enable_set_augments?: boolean;
	    enable_inline_augments?: boolean;
	    prevent_augment_ml_bump?: boolean;
	    baseline_bonuses?: BaselineBonus[];
	    bonus_equivalence_rules?: BonusEquivalenceRule[];
	    tier_slacks?: Record<number, number>;
	    reserved_augment_slots?: Record<string, number>;
	    enable_cross_slot_aug_repack?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new OptimizationPayload(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.gearset_name = source["gearset_name"];
	        this.max_level = source["max_level"];
	        this.build_type = source["build_type"];
	        this.weapon_style = source["weapon_style"];
	        this.swashbuckling = source["swashbuckling"];
	        this.offhand_style = source["offhand_style"];
	        this.weapon_damage_type = source["weapon_damage_type"];
	        this.weapon_type = source["weapon_type"];
	        this.caster_restrict_weapon_families = source["caster_restrict_weapon_families"];
	        this.caster_spellpowers = source["caster_spellpowers"];
	        this.caster_schools = source["caster_schools"];
	        this.stat_priorities = this.convertValues(source["stat_priorities"], StatPriorityEntry);
	        this.armor_restriction = source["armor_restriction"];
	        this.reserved_minor_artifact_slot = source["reserved_minor_artifact_slot"];
	        this.minor_artifact_filigree_slots = source["minor_artifact_filigree_slots"];
	        this.weapon_filigree_slots = source["weapon_filigree_slots"];
	        this.exclude_gem_of_many_facets = source["exclude_gem_of_many_facets"];
	        this.exclude_rare_items = source["exclude_rare_items"];
	        this.runearm_use = source["runearm_use"];
	        this.excluded_packs = source["excluded_packs"];
	        this.excluded_items = source["excluded_items"];
	        this.owned_item_names = source["owned_item_names"];
	        this.raid_item_limit = source["raid_item_limit"];
	        this.rare_item_limit = source["rare_item_limit"];
	        this.raid_augment_policy = source["raid_augment_policy"];
	        this.rare_augment_policy = source["rare_augment_policy"];
	        this.is_dino_artifact = source["is_dino_artifact"];
	        this.output_filename = source["output_filename"];
	        this.pre_equipped = source["pre_equipped"];
	        this.pre_filled_augments = source["pre_filled_augments"];
	        this.pre_filled_filigrees = source["pre_filled_filigrees"];
	        this.checklist_owned = source["checklist_owned"];
	        this.calculate_only = source["calculate_only"];
	        this.maximize_colorless_first = source["maximize_colorless_first"];
	        this.gear_preference = source["gear_preference"];
	        this.max_search_time = source["max_search_time"];
	        this.mode = source["mode"];
	        this.top_k = source["top_k"];
	        this.diversity_min_diff = source["diversity_min_diff"];
	        this.compare_paradigms = source["compare_paradigms"];
	        this.raid_selections = this.convertValues(source["raid_selections"], RaidSelectionRule, true);
	        this.armor_restrictions = source["armor_restrictions"];
	        this.max_asf = source["max_asf"];
	        this.min_max_dex = source["min_max_dex"];
	        this.require_centered = source["require_centered"];
	        this.owned_preference_mode = source["owned_preference_mode"];
	        this.unowned_item_penalty = source["unowned_item_penalty"];
	        this.raid_item_penalty = source["raid_item_penalty"];
	        this.enable_set_augments = source["enable_set_augments"];
	        this.enable_inline_augments = source["enable_inline_augments"];
	        this.prevent_augment_ml_bump = source["prevent_augment_ml_bump"];
	        this.baseline_bonuses = this.convertValues(source["baseline_bonuses"], BaselineBonus);
	        this.bonus_equivalence_rules = this.convertValues(source["bonus_equivalence_rules"], BonusEquivalenceRule);
	        this.tier_slacks = source["tier_slacks"];
	        this.reserved_augment_slots = source["reserved_augment_slots"];
	        this.enable_cross_slot_aug_repack = source["enable_cross_slot_aug_repack"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DecodedShareCode {
	    success: boolean;
	    errorMessage?: string;
	    payload: OptimizationPayload;
	    gearsetName: string;
	    maxLevel: number;
	    buildType: string;
	    weaponStyle: string;
	    priorityCount: number;
	    slotCount: number;
	    augmentCount: number;
	    filigreeCount: number;
	    baselineCount: number;
	
	    static createFrom(source: any = {}) {
	        return new DecodedShareCode(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.errorMessage = source["errorMessage"];
	        this.payload = this.convertValues(source["payload"], OptimizationPayload);
	        this.gearsetName = source["gearsetName"];
	        this.maxLevel = source["maxLevel"];
	        this.buildType = source["buildType"];
	        this.weaponStyle = source["weaponStyle"];
	        this.priorityCount = source["priorityCount"];
	        this.slotCount = source["slotCount"];
	        this.augmentCount = source["augmentCount"];
	        this.filigreeCount = source["filigreeCount"];
	        this.baselineCount = source["baselineCount"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class EffectDetail {
	    stat: string;
	    value: number;
	    bonusType: string;
	    sourceName: string;
	    sourceKind?: string;
	
	    static createFrom(source: any = {}) {
	        return new EffectDetail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stat = source["stat"];
	        this.value = source["value"];
	        this.bonusType = source["bonusType"];
	        this.sourceName = source["sourceName"];
	        this.sourceKind = source["sourceKind"];
	    }
	}
	export class GearsetChecksumResult {
	    hasChecksum: boolean;
	    valid: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GearsetChecksumResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hasChecksum = source["hasChecksum"];
	        this.valid = source["valid"];
	    }
	}
	export class GearsetWarning {
	    kind: string;
	    slot?: string;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new GearsetWarning(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.slot = source["slot"];
	        this.message = source["message"];
	    }
	}
	export class LadderFarmingItem {
	    name: string;
	    slot: string;
	    ml: number;
	    pack?: string;
	    isRaid: boolean;
	    isRare?: boolean;
	    rareSource?: string;
	    firstLevel: number;
	    lastLevel: number;
	    levels: number[];
	
	    static createFrom(source: any = {}) {
	        return new LadderFarmingItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.slot = source["slot"];
	        this.ml = source["ml"];
	        this.pack = source["pack"];
	        this.isRaid = source["isRaid"];
	        this.isRare = source["isRare"];
	        this.rareSource = source["rareSource"];
	        this.firstLevel = source["firstLevel"];
	        this.lastLevel = source["lastLevel"];
	        this.levels = source["levels"];
	    }
	}
	export class LadderPackSummary {
	    pack: string;
	    itemCount: number;
	    raidCount: number;
	
	    static createFrom(source: any = {}) {
	        return new LadderPackSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pack = source["pack"];
	        this.itemCount = source["itemCount"];
	        this.raidCount = source["raidCount"];
	    }
	}
	export class LadderFarmingSummary {
	    items: LadderFarmingItem[];
	    packs: LadderPackSummary[];
	    totalUniqueItems: number;
	    totalRaidItems: number;
	    totalCarriedTransitions: number;
	
	    static createFrom(source: any = {}) {
	        return new LadderFarmingSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.items = this.convertValues(source["items"], LadderFarmingItem);
	        this.packs = this.convertValues(source["packs"], LadderPackSummary);
	        this.totalUniqueItems = source["totalUniqueItems"];
	        this.totalRaidItems = source["totalRaidItems"];
	        this.totalCarriedTransitions = source["totalCarriedTransitions"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ReconciliationReport {
	    status: string;
	    elapsedSeconds: number;
	
	    static createFrom(source: any = {}) {
	        return new ReconciliationReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.elapsedSeconds = source["elapsedSeconds"];
	    }
	}
	export class TierStageReport {
	    tier: number;
	    goalValue?: number;
	    status: string;
	    proven: boolean;
	    budgetSeconds: number;
	    elapsedSeconds: number;
	    folded: number[];
	
	    static createFrom(source: any = {}) {
	        return new TierStageReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tier = source["tier"];
	        this.goalValue = source["goalValue"];
	        this.status = source["status"];
	        this.proven = source["proven"];
	        this.budgetSeconds = source["budgetSeconds"];
	        this.elapsedSeconds = source["elapsedSeconds"];
	        this.folded = source["folded"];
	    }
	}
	export class TierReport {
	    stages: TierStageReport[];
	    consolidation?: ConsolidationReport;
	    reconciliation?: ReconciliationReport;
	    totalElapsedSeconds: number;
	    degraded: boolean;
	    notes: string[];
	
	    static createFrom(source: any = {}) {
	        return new TierReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stages = this.convertValues(source["stages"], TierStageReport);
	        this.consolidation = this.convertValues(source["consolidation"], ConsolidationReport);
	        this.reconciliation = this.convertValues(source["reconciliation"], ReconciliationReport);
	        this.totalElapsedSeconds = source["totalElapsedSeconds"];
	        this.degraded = source["degraded"];
	        this.notes = source["notes"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ResultPayload {
	    success: boolean;
	    timeTaken: number;
	    gearSet: Record<string, any>;
	    realizedStats?: Record<string, any>;
	    activeSets?: string[];
	    equivalentSetMembers?: Record<string, string[]>;
	    freeAugmentSlots?: Record<string, number>;
	    filigrees?: Record<string, string[]>;
	    allEffects?: Record<string, any>;
	    otherStats?: Record<string, number>;
	    allEffectsDetail?: EffectDetail[];
	    warnings?: GearsetWarning[];
	    slots?: Record<string, any>;
	    errorMessage?: string;
	    tierReport?: TierReport;
	    tierScores?: Record<string, number>;
	    priorityTiers?: Record<string, number>;
	    unmetTier4?: string[];
	    unmatchedPriorities?: string[];
	    degraded?: boolean;
	    alternativeGearsets?: any[];
	    paradigmComparison?: Record<string, any>;
	    unmetFloors?: any[];
	    swapSummary?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new ResultPayload(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.timeTaken = source["timeTaken"];
	        this.gearSet = source["gearSet"];
	        this.realizedStats = source["realizedStats"];
	        this.activeSets = source["activeSets"];
	        this.equivalentSetMembers = source["equivalentSetMembers"];
	        this.freeAugmentSlots = source["freeAugmentSlots"];
	        this.filigrees = source["filigrees"];
	        this.allEffects = source["allEffects"];
	        this.otherStats = source["otherStats"];
	        this.allEffectsDetail = this.convertValues(source["allEffectsDetail"], EffectDetail);
	        this.warnings = this.convertValues(source["warnings"], GearsetWarning);
	        this.slots = source["slots"];
	        this.errorMessage = source["errorMessage"];
	        this.tierReport = this.convertValues(source["tierReport"], TierReport);
	        this.tierScores = source["tierScores"];
	        this.priorityTiers = source["priorityTiers"];
	        this.unmetTier4 = source["unmetTier4"];
	        this.unmatchedPriorities = source["unmatchedPriorities"];
	        this.degraded = source["degraded"];
	        this.alternativeGearsets = source["alternativeGearsets"];
	        this.paradigmComparison = source["paradigmComparison"];
	        this.unmetFloors = source["unmetFloors"];
	        this.swapSummary = source["swapSummary"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LadderMilestone {
	    level: number;
	    success: boolean;
	    errorMessage?: string;
	    result?: ResultPayload;
	    carryForwardSlots: string[];
	    newSlots: string[];
	    carriedCount: number;
	    totalSlots: number;
	
	    static createFrom(source: any = {}) {
	        return new LadderMilestone(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.level = source["level"];
	        this.success = source["success"];
	        this.errorMessage = source["errorMessage"];
	        this.result = this.convertValues(source["result"], ResultPayload);
	        this.carryForwardSlots = source["carryForwardSlots"];
	        this.newSlots = source["newSlots"];
	        this.carriedCount = source["carriedCount"];
	        this.totalSlots = source["totalSlots"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class LadderStatRow {
	    stat: string;
	    tier: number;
	    values: Record<string, number>;
	
	    static createFrom(source: any = {}) {
	        return new LadderStatRow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stat = source["stat"];
	        this.tier = source["tier"];
	        this.values = source["values"];
	    }
	}
	export class LevelingLadderPayload {
	    gearset_name: string;
	    max_level: number;
	    build_type: string;
	    weapon_style: string;
	    swashbuckling: boolean;
	    offhand_style: string;
	    weapon_damage_type?: string;
	    weapon_type?: string;
	    caster_restrict_weapon_families: boolean;
	    caster_spellpowers: string[];
	    caster_schools: string[];
	    stat_priorities: StatPriorityEntry[];
	    armor_restriction: string;
	    reserved_minor_artifact_slot: string;
	    minor_artifact_filigree_slots: number;
	    weapon_filigree_slots?: number;
	    exclude_gem_of_many_facets: boolean;
	    exclude_rare_items: boolean;
	    runearm_use: boolean;
	    excluded_packs: string[];
	    excluded_items?: string[];
	    owned_item_names?: string[];
	    raid_item_limit: number;
	    rare_item_limit?: number;
	    raid_augment_policy?: string;
	    rare_augment_policy?: string;
	    is_dino_artifact: boolean;
	    output_filename: string;
	    pre_equipped: Record<string, string>;
	    pre_filled_augments: Record<string, any>;
	    pre_filled_filigrees: Record<string, string[]>;
	    checklist_owned?: Record<string, boolean>;
	    calculate_only: boolean;
	    maximize_colorless_first?: boolean;
	    gear_preference?: string;
	    max_search_time?: number;
	    mode?: string;
	    top_k?: number;
	    diversity_min_diff?: number;
	    compare_paradigms?: boolean;
	    raid_selections?: Record<string, RaidSelectionRule>;
	    armor_restrictions?: string[];
	    max_asf?: number;
	    min_max_dex?: number;
	    require_centered?: boolean;
	    owned_preference_mode?: string;
	    unowned_item_penalty?: number;
	    raid_item_penalty?: number;
	    enable_set_augments?: boolean;
	    enable_inline_augments?: boolean;
	    prevent_augment_ml_bump?: boolean;
	    baseline_bonuses?: BaselineBonus[];
	    bonus_equivalence_rules?: BonusEquivalenceRule[];
	    tier_slacks?: Record<number, number>;
	    reserved_augment_slots?: Record<string, number>;
	    enable_cross_slot_aug_repack?: boolean;
	    ladder_breakpoints: number[];
	    prefer_carry_forward: boolean;
	
	    static createFrom(source: any = {}) {
	        return new LevelingLadderPayload(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.gearset_name = source["gearset_name"];
	        this.max_level = source["max_level"];
	        this.build_type = source["build_type"];
	        this.weapon_style = source["weapon_style"];
	        this.swashbuckling = source["swashbuckling"];
	        this.offhand_style = source["offhand_style"];
	        this.weapon_damage_type = source["weapon_damage_type"];
	        this.weapon_type = source["weapon_type"];
	        this.caster_restrict_weapon_families = source["caster_restrict_weapon_families"];
	        this.caster_spellpowers = source["caster_spellpowers"];
	        this.caster_schools = source["caster_schools"];
	        this.stat_priorities = this.convertValues(source["stat_priorities"], StatPriorityEntry);
	        this.armor_restriction = source["armor_restriction"];
	        this.reserved_minor_artifact_slot = source["reserved_minor_artifact_slot"];
	        this.minor_artifact_filigree_slots = source["minor_artifact_filigree_slots"];
	        this.weapon_filigree_slots = source["weapon_filigree_slots"];
	        this.exclude_gem_of_many_facets = source["exclude_gem_of_many_facets"];
	        this.exclude_rare_items = source["exclude_rare_items"];
	        this.runearm_use = source["runearm_use"];
	        this.excluded_packs = source["excluded_packs"];
	        this.excluded_items = source["excluded_items"];
	        this.owned_item_names = source["owned_item_names"];
	        this.raid_item_limit = source["raid_item_limit"];
	        this.rare_item_limit = source["rare_item_limit"];
	        this.raid_augment_policy = source["raid_augment_policy"];
	        this.rare_augment_policy = source["rare_augment_policy"];
	        this.is_dino_artifact = source["is_dino_artifact"];
	        this.output_filename = source["output_filename"];
	        this.pre_equipped = source["pre_equipped"];
	        this.pre_filled_augments = source["pre_filled_augments"];
	        this.pre_filled_filigrees = source["pre_filled_filigrees"];
	        this.checklist_owned = source["checklist_owned"];
	        this.calculate_only = source["calculate_only"];
	        this.maximize_colorless_first = source["maximize_colorless_first"];
	        this.gear_preference = source["gear_preference"];
	        this.max_search_time = source["max_search_time"];
	        this.mode = source["mode"];
	        this.top_k = source["top_k"];
	        this.diversity_min_diff = source["diversity_min_diff"];
	        this.compare_paradigms = source["compare_paradigms"];
	        this.raid_selections = this.convertValues(source["raid_selections"], RaidSelectionRule, true);
	        this.armor_restrictions = source["armor_restrictions"];
	        this.max_asf = source["max_asf"];
	        this.min_max_dex = source["min_max_dex"];
	        this.require_centered = source["require_centered"];
	        this.owned_preference_mode = source["owned_preference_mode"];
	        this.unowned_item_penalty = source["unowned_item_penalty"];
	        this.raid_item_penalty = source["raid_item_penalty"];
	        this.enable_set_augments = source["enable_set_augments"];
	        this.enable_inline_augments = source["enable_inline_augments"];
	        this.prevent_augment_ml_bump = source["prevent_augment_ml_bump"];
	        this.baseline_bonuses = this.convertValues(source["baseline_bonuses"], BaselineBonus);
	        this.bonus_equivalence_rules = this.convertValues(source["bonus_equivalence_rules"], BonusEquivalenceRule);
	        this.tier_slacks = source["tier_slacks"];
	        this.reserved_augment_slots = source["reserved_augment_slots"];
	        this.enable_cross_slot_aug_repack = source["enable_cross_slot_aug_repack"];
	        this.ladder_breakpoints = source["ladder_breakpoints"];
	        this.prefer_carry_forward = source["prefer_carry_forward"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LevelingLadderResult {
	    success: boolean;
	    errorMessage?: string;
	    timeTaken: number;
	    breakpoints: number[];
	    preferCarryForward: boolean;
	    milestones: LadderMilestone[];
	    statProgression: LadderStatRow[];
	    farmingSummary?: LadderFarmingSummary;
	    warnings?: GearsetWarning[];
	
	    static createFrom(source: any = {}) {
	        return new LevelingLadderResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.errorMessage = source["errorMessage"];
	        this.timeTaken = source["timeTaken"];
	        this.breakpoints = source["breakpoints"];
	        this.preferCarryForward = source["preferCarryForward"];
	        this.milestones = this.convertValues(source["milestones"], LadderMilestone);
	        this.statProgression = this.convertValues(source["statProgression"], LadderStatRow);
	        this.farmingSummary = this.convertValues(source["farmingSummary"], LadderFarmingSummary);
	        this.warnings = this.convertValues(source["warnings"], GearsetWarning);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LoadedBuildPayload {
	    uuid: string;
	    name: string;
	    config: OptimizationPayload;
	    orphans?: appdb.Orphan[];
	
	    static createFrom(source: any = {}) {
	        return new LoadedBuildPayload(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.uuid = source["uuid"];
	        this.name = source["name"];
	        this.config = this.convertValues(source["config"], OptimizationPayload);
	        this.orphans = this.convertValues(source["orphans"], appdb.Orphan);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	export class RecalculationRequest {
	    gearset_name: string;
	    max_level: number;
	    build_type: string;
	    stat_priorities: StatPriorityEntry[];
	    pre_equipped: Record<string, string>;
	    pre_filled_augments: Record<string, any>;
	    pre_filled_filigrees: Record<string, string[]>;
	    baseline_bonuses?: BaselineBonus[];
	
	    static createFrom(source: any = {}) {
	        return new RecalculationRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.gearset_name = source["gearset_name"];
	        this.max_level = source["max_level"];
	        this.build_type = source["build_type"];
	        this.stat_priorities = this.convertValues(source["stat_priorities"], StatPriorityEntry);
	        this.pre_equipped = source["pre_equipped"];
	        this.pre_filled_augments = source["pre_filled_augments"];
	        this.pre_filled_filigrees = source["pre_filled_filigrees"];
	        this.baseline_bonuses = this.convertValues(source["baseline_bonuses"], BaselineBonus);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	export class ShareCodeResult {
	    success: boolean;
	    code: string;
	    byteLength: number;
	    discordFriendly: boolean;
	    errorMessage?: string;
	
	    static createFrom(source: any = {}) {
	        return new ShareCodeResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.code = source["code"];
	        this.byteLength = source["byteLength"];
	        this.discordFriendly = source["discordFriendly"];
	        this.errorMessage = source["errorMessage"];
	    }
	}
	
	export class StatSearchEntry {
	    sourceType: string;
	    sourceName: string;
	    bonusType: string;
	    value: number;
	    ml: number;
	    slots?: string[];
	    pack?: string;
	    stats?: string[];
	    isRaid?: boolean;
	    isRare?: boolean;
	    rareSource?: string;
	
	    static createFrom(source: any = {}) {
	        return new StatSearchEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sourceType = source["sourceType"];
	        this.sourceName = source["sourceName"];
	        this.bonusType = source["bonusType"];
	        this.value = source["value"];
	        this.ml = source["ml"];
	        this.slots = source["slots"];
	        this.pack = source["pack"];
	        this.stats = source["stats"];
	        this.isRaid = source["isRaid"];
	        this.isRare = source["isRare"];
	        this.rareSource = source["rareSource"];
	    }
	}
	export class StatSearchResult {
	    stat: string;
	    mode?: string;
	    results: StatSearchEntry[];
	    success: boolean;
	    errorMessage?: string;
	
	    static createFrom(source: any = {}) {
	        return new StatSearchResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stat = source["stat"];
	        this.mode = source["mode"];
	        this.results = this.convertValues(source["results"], StatSearchEntry);
	        this.success = source["success"];
	        this.errorMessage = source["errorMessage"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class StatSetPriority {
	    stat: string;
	    tier: number;
	    cap?: number;
	
	    static createFrom(source: any = {}) {
	        return new StatSetPriority(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stat = source["stat"];
	        this.tier = source["tier"];
	        this.cap = source["cap"];
	    }
	}
	export class StatSet {
	    id: string;
	    name: string;
	    buildTypes: string[];
	    description: string;
	    notes?: string;
	    priorities: StatSetPriority[];
	
	    static createFrom(source: any = {}) {
	        return new StatSet(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.buildTypes = source["buildTypes"];
	        this.description = source["description"];
	        this.notes = source["notes"];
	        this.priorities = this.convertValues(source["priorities"], StatSetPriority);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class StatSetsFile {
	    version: number;
	    sets: StatSet[];
	
	    static createFrom(source: any = {}) {
	        return new StatSetsFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.sets = this.convertValues(source["sets"], StatSet);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SwapSetPayload {
	    gearset_name: string;
	    max_level: number;
	    build_type: string;
	    weapon_style: string;
	    swashbuckling: boolean;
	    offhand_style: string;
	    weapon_damage_type?: string;
	    weapon_type?: string;
	    caster_restrict_weapon_families: boolean;
	    caster_spellpowers: string[];
	    caster_schools: string[];
	    stat_priorities: StatPriorityEntry[];
	    armor_restriction: string;
	    reserved_minor_artifact_slot: string;
	    minor_artifact_filigree_slots: number;
	    weapon_filigree_slots?: number;
	    exclude_gem_of_many_facets: boolean;
	    exclude_rare_items: boolean;
	    runearm_use: boolean;
	    excluded_packs: string[];
	    excluded_items?: string[];
	    owned_item_names?: string[];
	    raid_item_limit: number;
	    rare_item_limit?: number;
	    raid_augment_policy?: string;
	    rare_augment_policy?: string;
	    is_dino_artifact: boolean;
	    output_filename: string;
	    pre_equipped: Record<string, string>;
	    pre_filled_augments: Record<string, any>;
	    pre_filled_filigrees: Record<string, string[]>;
	    checklist_owned?: Record<string, boolean>;
	    calculate_only: boolean;
	    maximize_colorless_first?: boolean;
	    gear_preference?: string;
	    max_search_time?: number;
	    mode?: string;
	    top_k?: number;
	    diversity_min_diff?: number;
	    compare_paradigms?: boolean;
	    raid_selections?: Record<string, RaidSelectionRule>;
	    armor_restrictions?: string[];
	    max_asf?: number;
	    min_max_dex?: number;
	    require_centered?: boolean;
	    owned_preference_mode?: string;
	    unowned_item_penalty?: number;
	    raid_item_penalty?: number;
	    enable_set_augments?: boolean;
	    enable_inline_augments?: boolean;
	    prevent_augment_ml_bump?: boolean;
	    baseline_bonuses?: BaselineBonus[];
	    bonus_equivalence_rules?: BonusEquivalenceRule[];
	    tier_slacks?: Record<number, number>;
	    reserved_augment_slots?: Record<string, number>;
	    enable_cross_slot_aug_repack?: boolean;
	    base_equipped: Record<string, string>;
	    swap_slots?: string[];
	    max_swapped_slots?: number;
	    preserve_core_sets: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SwapSetPayload(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.gearset_name = source["gearset_name"];
	        this.max_level = source["max_level"];
	        this.build_type = source["build_type"];
	        this.weapon_style = source["weapon_style"];
	        this.swashbuckling = source["swashbuckling"];
	        this.offhand_style = source["offhand_style"];
	        this.weapon_damage_type = source["weapon_damage_type"];
	        this.weapon_type = source["weapon_type"];
	        this.caster_restrict_weapon_families = source["caster_restrict_weapon_families"];
	        this.caster_spellpowers = source["caster_spellpowers"];
	        this.caster_schools = source["caster_schools"];
	        this.stat_priorities = this.convertValues(source["stat_priorities"], StatPriorityEntry);
	        this.armor_restriction = source["armor_restriction"];
	        this.reserved_minor_artifact_slot = source["reserved_minor_artifact_slot"];
	        this.minor_artifact_filigree_slots = source["minor_artifact_filigree_slots"];
	        this.weapon_filigree_slots = source["weapon_filigree_slots"];
	        this.exclude_gem_of_many_facets = source["exclude_gem_of_many_facets"];
	        this.exclude_rare_items = source["exclude_rare_items"];
	        this.runearm_use = source["runearm_use"];
	        this.excluded_packs = source["excluded_packs"];
	        this.excluded_items = source["excluded_items"];
	        this.owned_item_names = source["owned_item_names"];
	        this.raid_item_limit = source["raid_item_limit"];
	        this.rare_item_limit = source["rare_item_limit"];
	        this.raid_augment_policy = source["raid_augment_policy"];
	        this.rare_augment_policy = source["rare_augment_policy"];
	        this.is_dino_artifact = source["is_dino_artifact"];
	        this.output_filename = source["output_filename"];
	        this.pre_equipped = source["pre_equipped"];
	        this.pre_filled_augments = source["pre_filled_augments"];
	        this.pre_filled_filigrees = source["pre_filled_filigrees"];
	        this.checklist_owned = source["checklist_owned"];
	        this.calculate_only = source["calculate_only"];
	        this.maximize_colorless_first = source["maximize_colorless_first"];
	        this.gear_preference = source["gear_preference"];
	        this.max_search_time = source["max_search_time"];
	        this.mode = source["mode"];
	        this.top_k = source["top_k"];
	        this.diversity_min_diff = source["diversity_min_diff"];
	        this.compare_paradigms = source["compare_paradigms"];
	        this.raid_selections = this.convertValues(source["raid_selections"], RaidSelectionRule, true);
	        this.armor_restrictions = source["armor_restrictions"];
	        this.max_asf = source["max_asf"];
	        this.min_max_dex = source["min_max_dex"];
	        this.require_centered = source["require_centered"];
	        this.owned_preference_mode = source["owned_preference_mode"];
	        this.unowned_item_penalty = source["unowned_item_penalty"];
	        this.raid_item_penalty = source["raid_item_penalty"];
	        this.enable_set_augments = source["enable_set_augments"];
	        this.enable_inline_augments = source["enable_inline_augments"];
	        this.prevent_augment_ml_bump = source["prevent_augment_ml_bump"];
	        this.baseline_bonuses = this.convertValues(source["baseline_bonuses"], BaselineBonus);
	        this.bonus_equivalence_rules = this.convertValues(source["bonus_equivalence_rules"], BonusEquivalenceRule);
	        this.tier_slacks = source["tier_slacks"];
	        this.reserved_augment_slots = source["reserved_augment_slots"];
	        this.enable_cross_slot_aug_repack = source["enable_cross_slot_aug_repack"];
	        this.base_equipped = source["base_equipped"];
	        this.swap_slots = source["swap_slots"];
	        this.max_swapped_slots = source["max_swapped_slots"];
	        this.preserve_core_sets = source["preserve_core_sets"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	export class TroveOwnedItem {
	    name: string;
	    minLevel: number;
	    packId?: string;
	    character?: string;
	    location?: string;
	
	    static createFrom(source: any = {}) {
	        return new TroveOwnedItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.minLevel = source["minLevel"];
	        this.packId = source["packId"];
	        this.character = source["character"];
	        this.location = source["location"];
	    }
	}
	export class TroveLoadResult {
	    success: boolean;
	    errorMessage?: string;
	    fileName: string;
	    totalRows: number;
	    ownedNames: string[];
	    items: TroveOwnedItem[];
	
	    static createFrom(source: any = {}) {
	        return new TroveLoadResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.errorMessage = source["errorMessage"];
	        this.fileName = source["fileName"];
	        this.totalRows = source["totalRows"];
	        this.ownedNames = source["ownedNames"];
	        this.items = this.convertValues(source["items"], TroveOwnedItem);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace models {
	
	export class XMLRequirement {
	    Type: string;
	    Item: string;
	
	    static createFrom(source: any = {}) {
	        return new XMLRequirement(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Type = source["Type"];
	        this.Item = source["Item"];
	    }
	}
	export class XMLEffect {
	    Types: string[];
	    Bonus: string;
	    Item: string[];
	    AType: string;
	    Amount: string;
	    Requirements: XMLRequirement[];
	
	    static createFrom(source: any = {}) {
	        return new XMLEffect(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Types = source["Types"];
	        this.Bonus = source["Bonus"];
	        this.Item = source["Item"];
	        this.AType = source["AType"];
	        this.Amount = source["Amount"];
	        this.Requirements = this.convertValues(source["Requirements"], XMLRequirement);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class XMLAugment {
	    Name: string;
	    Description: string;
	    Types: string[];
	    MinLevel: number;
	    is_rare?: boolean;
	    is_raid?: boolean;
	    rare_source?: string;
	    SetBonuses: string[];
	    SuppressSetBonus?: string;
	    Effects: XMLEffect[];
	
	    static createFrom(source: any = {}) {
	        return new XMLAugment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Name = source["Name"];
	        this.Description = source["Description"];
	        this.Types = source["Types"];
	        this.MinLevel = source["MinLevel"];
	        this.is_rare = source["is_rare"];
	        this.is_raid = source["is_raid"];
	        this.rare_source = source["rare_source"];
	        this.SetBonuses = source["SetBonuses"];
	        this.SuppressSetBonus = source["SuppressSetBonus"];
	        this.Effects = this.convertValues(source["Effects"], XMLEffect);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class XMLBaseDice {
	    Number: string;
	    Sides: string;
	
	    static createFrom(source: any = {}) {
	        return new XMLBaseDice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Number = source["Number"];
	        this.Sides = source["Sides"];
	    }
	}
	export class XMLBuff {
	    Type: string;
	    Item: string;
	    Description1: string;
	    Value1: string;
	    Value2: string;
	    BonusType: string;
	
	    static createFrom(source: any = {}) {
	        return new XMLBuff(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Type = source["Type"];
	        this.Item = source["Item"];
	        this.Description1 = source["Description1"];
	        this.Value1 = source["Value1"];
	        this.Value2 = source["Value2"];
	        this.BonusType = source["BonusType"];
	    }
	}
	
	export class XMLEmbeddedAugment {
	    Name: string;
	    Description: string;
	    MinLevel: string;
	    Icon: string;
	    GrantAugment: string;
	    AddAugment: string;
	    SetBonus: string;
	    Effects: XMLEffect[];
	
	    static createFrom(source: any = {}) {
	        return new XMLEmbeddedAugment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Name = source["Name"];
	        this.Description = source["Description"];
	        this.MinLevel = source["MinLevel"];
	        this.Icon = source["Icon"];
	        this.GrantAugment = source["GrantAugment"];
	        this.AddAugment = source["AddAugment"];
	        this.SetBonus = source["SetBonus"];
	        this.Effects = this.convertValues(source["Effects"], XMLEffect);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class XMLEquipmentSlot {
	    Slots: xml.Name[];
	
	    static createFrom(source: any = {}) {
	        return new XMLEquipmentSlot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Slots = this.convertValues(source["Slots"], xml.Name);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class XMLFiligree {
	    Name: string;
	    Description: string;
	    Menu: string;
	    SetName: string;
	    Effects: XMLEffect[];
	
	    static createFrom(source: any = {}) {
	        return new XMLFiligree(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Name = source["Name"];
	        this.Description = source["Description"];
	        this.Menu = source["Menu"];
	        this.SetName = source["SetName"];
	        this.Effects = this.convertValues(source["Effects"], XMLEffect);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class XMLItemAugment {
	    Type: string;
	    SelectedAugment: string;
	    SelectedLevelIndex: string;
	    Augments: XMLEmbeddedAugment[];
	
	    static createFrom(source: any = {}) {
	        return new XMLItemAugment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Type = source["Type"];
	        this.SelectedAugment = source["SelectedAugment"];
	        this.SelectedLevelIndex = source["SelectedLevelIndex"];
	        this.Augments = this.convertValues(source["Augments"], XMLEmbeddedAugment);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class XMLItem {
	    Name: string;
	    Description: string;
	    MinLevel: number;
	    EquipmentSlot: XMLEquipmentSlot;
	    DropLocations: string[];
	    ItemAugments: XMLItemAugment[];
	    MinorArtifact?: string;
	    Icon: string;
	    Material: string;
	    SetBonuses: string[];
	    Buffs: XMLBuff[];
	    Effects: XMLEffect[];
	    Weapon: string;
	    AttackModifier: string;
	    DamageModifier: string;
	    DRBypass: string[];
	    WeaponDamage: string;
	    BaseDice?: XMLBaseDice;
	    CriticalMultiplier: string;
	    CriticalThreatRange: string;
	    Armor: string;
	    ArmorBonus: string;
	    ShieldBonus: string;
	    MaximumDexterityBonus: string;
	    ArcaneSpellFailure: string;
	    ArmorCheckPenalty: string;
	    pack_id?: string;
	    adventure_pack?: string;
	    wiki_url?: string;
	    is_raid?: boolean;
	    is_rare?: boolean;
	    rare_source?: string;
	    raid_name?: string;
	
	    static createFrom(source: any = {}) {
	        return new XMLItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Name = source["Name"];
	        this.Description = source["Description"];
	        this.MinLevel = source["MinLevel"];
	        this.EquipmentSlot = this.convertValues(source["EquipmentSlot"], XMLEquipmentSlot);
	        this.DropLocations = source["DropLocations"];
	        this.ItemAugments = this.convertValues(source["ItemAugments"], XMLItemAugment);
	        this.MinorArtifact = source["MinorArtifact"];
	        this.Icon = source["Icon"];
	        this.Material = source["Material"];
	        this.SetBonuses = source["SetBonuses"];
	        this.Buffs = this.convertValues(source["Buffs"], XMLBuff);
	        this.Effects = this.convertValues(source["Effects"], XMLEffect);
	        this.Weapon = source["Weapon"];
	        this.AttackModifier = source["AttackModifier"];
	        this.DamageModifier = source["DamageModifier"];
	        this.DRBypass = source["DRBypass"];
	        this.WeaponDamage = source["WeaponDamage"];
	        this.BaseDice = this.convertValues(source["BaseDice"], XMLBaseDice);
	        this.CriticalMultiplier = source["CriticalMultiplier"];
	        this.CriticalThreatRange = source["CriticalThreatRange"];
	        this.Armor = source["Armor"];
	        this.ArmorBonus = source["ArmorBonus"];
	        this.ShieldBonus = source["ShieldBonus"];
	        this.MaximumDexterityBonus = source["MaximumDexterityBonus"];
	        this.ArcaneSpellFailure = source["ArcaneSpellFailure"];
	        this.ArmorCheckPenalty = source["ArmorCheckPenalty"];
	        this.pack_id = source["pack_id"];
	        this.adventure_pack = source["adventure_pack"];
	        this.wiki_url = source["wiki_url"];
	        this.is_raid = source["is_raid"];
	        this.is_rare = source["is_rare"];
	        this.rare_source = source["rare_source"];
	        this.raid_name = source["raid_name"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	export class XMLSetTier {
	    EquippedCount: string;
	    Description: string;
	    Effects: XMLEffect[];
	
	    static createFrom(source: any = {}) {
	        return new XMLSetTier(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.EquippedCount = source["EquippedCount"];
	        this.Description = source["Description"];
	        this.Effects = this.convertValues(source["Effects"], XMLEffect);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class XMLSetBonus {
	    Type: string;
	    Icon: string;
	    Tiers: XMLSetTier[];
	
	    static createFrom(source: any = {}) {
	        return new XMLSetBonus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Type = source["Type"];
	        this.Icon = source["Icon"];
	        this.Tiers = this.convertValues(source["Tiers"], XMLSetTier);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace xml {
	
	export class Name {
	    Space: string;
	    Local: string;
	
	    static createFrom(source: any = {}) {
	        return new Name(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Space = source["Space"];
	        this.Local = source["Local"];
	    }
	}

}

