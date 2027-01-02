import { combineBillingExpr } from '@/features/pricing/lib/billing-expr'
import type { UpdateOptionRequest } from '../types'
import type { ModelRatioData } from './model-pricing-core'

const numberMap = (value: string | undefined): Record<string, number> => {
  if (!value) return {}
  try {
    const parsed = JSON.parse(value)
    return parsed && typeof parsed === 'object' ? parsed : {}
  } catch {
    return {}
  }
}

const stringMap = (value: string | undefined): Record<string, string> => {
  if (!value) return {}
  try {
    const parsed = JSON.parse(value)
    return parsed && typeof parsed === 'object' ? parsed : {}
  } catch {
    return {}
  }
}

const optionValue = (options: UpdateOptionRequest[], key: string) =>
  options.find((option) => option.key === key)?.value

export function readAliasPricingData(
  options: UpdateOptionRequest[],
  alias: string,
): ModelRatioData {
  const price = numberMap(String(optionValue(options, 'ModelPrice') || ''))
  const ratio = numberMap(String(optionValue(options, 'ModelRatio') || ''))
  const cache = numberMap(String(optionValue(options, 'CacheRatio') || ''))
  const createCache = numberMap(String(optionValue(options, 'CreateCacheRatio') || ''))
  const completion = numberMap(String(optionValue(options, 'CompletionRatio') || ''))
  const image = numberMap(String(optionValue(options, 'ImageRatio') || ''))
  const audio = numberMap(String(optionValue(options, 'AudioRatio') || ''))
  const audioCompletion = numberMap(String(optionValue(options, 'AudioCompletionRatio') || ''))
  const mode = stringMap(String(optionValue(options, 'billing_setting.billing_mode') || ''))
  const expr = stringMap(String(optionValue(options, 'billing_setting.billing_expr') || ''))
  const contextTier = stringMap(String(optionValue(options, 'billing_setting.billing_context_tier') || ''))
  const contextCallTier = stringMap(String(optionValue(options, 'billing_setting.billing_context_tier_per_call') || ''))
  return {
    name: alias,
    price: price[alias] == null ? '' : String(price[alias]),
    ratio: ratio[alias] == null ? '' : String(ratio[alias]),
    cacheRatio: cache[alias] == null ? '' : String(cache[alias]),
    createCacheRatio: createCache[alias] == null ? '' : String(createCache[alias]),
    completionRatio: completion[alias] == null ? '' : String(completion[alias]),
    imageRatio: image[alias] == null ? '' : String(image[alias]),
    audioRatio: audio[alias] == null ? '' : String(audio[alias]),
    audioCompletionRatio:
      audioCompletion[alias] == null ? '' : String(audioCompletion[alias]),
    billingMode: mode[alias] as ModelRatioData['billingMode'],
    billingExpr: expr[alias],
    billingContextTier: contextTier[alias],
    billingContextTierPerCall: contextCallTier[alias],
  }
}

export function buildAliasPricingUpdates(
  options: UpdateOptionRequest[],
  data: ModelRatioData,
): UpdateOptionRequest[] {
  const name = data.name
  const updates: UpdateOptionRequest[] = []
  const numericFields = [
    ['ModelPrice', data.price],
    ['ModelRatio', data.ratio],
    ['CacheRatio', data.cacheRatio],
    ['CreateCacheRatio', data.createCacheRatio],
    ['CompletionRatio', data.completionRatio],
    ['ImageRatio', data.imageRatio],
    ['AudioRatio', data.audioRatio],
    ['AudioCompletionRatio', data.audioCompletionRatio],
  ] as const

  // Each option holds every model. Compare just this alias before serializing.
  let implicitMode = 'per-token'
  for (const [key, value] of numericFields) {
    const map = numberMap(String(optionValue(options, key) || ''))
    if (key === 'ModelPrice' && map[name] != null) implicitMode = 'per-request'
    const next = value ? Number(value) : undefined
    if (map[name] === next) continue
    if (next === undefined) delete map[name]
    else if (Number.isFinite(next)) map[name] = next
    else continue
    updates.push({ key, value: JSON.stringify(map) })
  }

  const expression = combineBillingExpr(
    data.billingExpr || '',
    data.requestRuleExpr || '',
  )
  const stringFields = [
    ['billing_setting.billing_expr', expression],
    ['billing_setting.billing_context_tier', data.billingContextTier],
    ['billing_setting.billing_context_tier_per_call', data.billingContextTierPerCall],
    // Store the payload before switching the active method.
    ['billing_setting.billing_mode', data.billingMode || implicitMode],
  ] as const
  for (const [key, value] of stringFields) {
    const map = stringMap(String(optionValue(options, key) || ''))
    const fallback = key === 'billing_setting.billing_mode' ? implicitMode : ''
    if ((map[name] || fallback) === (value || '')) continue
    if (value) map[name] = value
    else delete map[name]
    updates.push({ key, value: JSON.stringify(map) })
  }
  return updates
}
