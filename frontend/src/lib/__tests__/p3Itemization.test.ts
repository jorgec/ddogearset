import { describe, it, expect } from 'vitest';
import { defaultConfig } from '../store';
import { buildRecalculationRequest } from '../services/recalculate';
import { hydrateLanes, serializePriorities } from '../data/statPriorities';
import { main } from '../../../wailsjs/go/models';

describe('Phase P3-1 contracts', () => {
  it('forwards baseline_bonuses in buildRecalculationRequest without leaking search restrictions', () => {
    const cfg = defaultConfig();
    cfg.max_asf = 0;
    cfg.min_max_dex = 15;
    cfg.require_centered = true;
    cfg.enable_set_augments = true;
    cfg.owned_preference_mode = 'prefer';
    cfg.unowned_item_penalty = 0.6;
    cfg.raid_item_penalty = 0.5;
    cfg.baseline_bonuses = [
      main.BaselineBonus.createFrom({
        stat: 'Intelligence',
        bonus_type: 'Equipment',
        value: 12,
        source: 'Filigree Set',
      }),
    ];

    const req = buildRecalculationRequest(cfg);
    expect(req.baseline_bonuses).toHaveLength(1);
    expect(req.baseline_bonuses?.[0]).toMatchObject({
      stat: 'Intelligence',
      bonus_type: 'Equipment',
      value: 12,
      source: 'Filigree Set',
    });
    expect((req as any).max_asf).toBeUndefined();
    expect((req as any).owned_preference_mode).toBeUndefined();
    expect((req as any).enable_set_augments).toBeUndefined();
  });

  it('round-trips min_floor and omits zero/empty min_floor on serialization', () => {
    const entries = [
      main.StatPriorityEntry.createFrom({ stat: 'prr', tier: 3, min_floor: 45 }),
      main.StatPriorityEntry.createFrom({ stat: 'intelligence', tier: 1, min_floor: 0 }),
    ];
    const lanes = hydrateLanes(entries);
    expect(lanes[3][0].min_floor).toBe(45);
    expect(lanes[1][0].min_floor).toBeUndefined();

    const out = serializePriorities(lanes);
    expect(out.find((e) => e.stat === 'prr')?.min_floor).toBe(45);
    expect(out.find((e) => e.stat === 'intelligence')?.min_floor).toBeUndefined();
  });

  it('preserves explicit zero max_asf separately from unset', () => {
    const payload = main.OptimizationPayload.createFrom({
      ...defaultConfig(),
      max_asf: 0,
    });
    const raw = JSON.parse(JSON.stringify(payload));
    expect(raw.max_asf).toBe(0);
  });
});
