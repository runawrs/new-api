import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'

import {
  buildAliasPricingUpdates,
  readAliasPricingData,
} from '../alias-pricing-options'

describe('alias pricing saves', () => {
  const options = [
    { key: 'ModelRatio', value: '{ "other": 6, "alias": 1 }' },
    { key: 'CacheRatio', value: '{"alias":0,"other":0.5}' },
    { key: 'billing_setting.billing_expr', value: '{"other":"p * 2"}' },
  ]
  const draft = readAliasPricingData(options, 'alias')

  test('confirming unchanged prices requires no option writes', () => {
    const updates = buildAliasPricingUpdates(options, {
      ...draft,
      billingMode: 'per-token',
      ratio: '1.00',
    })
    assert.deepEqual(updates, [])
  })

  test('changing one price writes only its map and preserves other models', () => {
    const updates = buildAliasPricingUpdates(options, { ...draft, ratio: '0' })
    assert.deepEqual(updates.map((item) => item.key), ['ModelRatio'])
    assert.deepEqual(JSON.parse(String(updates[0].value)), { alias: 0, other: 6 })
  })

  test('clearing an explicit zero removes only the edited alias', () => {
    const updates = buildAliasPricingUpdates(options, { ...draft, cacheRatio: '' })
    assert.deepEqual(updates, [{ key: 'CacheRatio', value: '{"other":0.5}' }])
  })

  test('saves an expression and its rules before activating the mode', () => {
    const updates = buildAliasPricingUpdates(options, {
      ...draft,
      billingMode: 'tiered_expr',
      billingExpr: 'p + c',
      requestRuleExpr: '(p > 10 ? 2 : 1)',
    })
    assert.deepEqual(updates.map((item) => item.key), [
      'billing_setting.billing_expr',
      'billing_setting.billing_mode',
    ])
    assert.deepEqual(JSON.parse(String(updates[0].value)), {
      alias: '(p + c) * (p > 10 ? 2 : 1)',
      other: 'p * 2',
    })
  })

  test('preserves legacy fixed pricing without a redundant mode write', () => {
    const fixed = [{ key: 'ModelPrice', value: '{"alias":0}' }]
    const data = readAliasPricingData(fixed, 'alias')
    assert.deepEqual(
      buildAliasPricingUpdates(fixed, { ...data, billingMode: 'per-request' }),
      [],
    )
    assert.deepEqual(
      buildAliasPricingUpdates(fixed, { ...data, billingMode: 'per-token' }),
      [{ key: 'billing_setting.billing_mode', value: '{"alias":"per-token"}' }],
    )
  })
})
