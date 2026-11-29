export const DEFAULT_ACTIVITY_LIMIT = 10
export const MIN_ACTIVITY_LIMIT = 5
export const DEFAULT_ACTIVITY_ROW_HEIGHT = 36
export const BASE_ACTIVITY_ROW_GAP = 4
export const MAX_ACTIVITY_EXTRA_GAP = 4

export interface ActivityCapacityInput {
  isSideBySide: boolean
  rightColumnHeight: number
  topChromeHeight: number
  bottomChromeHeight: number
  rowHeight?: number
  baseGap?: number
  minItems?: number
  defaultItems?: number
  totalItems?: number
}

export interface ActivityCapacity {
  limit: number
  rowGap: number
}

/**
 * Computes how many recent-activity rows fit inside the allocated desktop card
 * height (matching the right column) and distributes small sub-row remainder
 * space evenly across gaps without pushing the row taller.
 */
export function computeActivityCapacity(input: ActivityCapacityInput): ActivityCapacity {
  const baseGap = input.baseGap ?? BASE_ACTIVITY_ROW_GAP
  const defaultItems = input.defaultItems ?? DEFAULT_ACTIVITY_LIMIT
  const minItems = input.minItems ?? MIN_ACTIVITY_LIMIT

  if (!input.isSideBySide || input.rightColumnHeight <= 0) {
    return { limit: defaultItems, rowGap: baseGap }
  }

  const rowHeight = input.rowHeight && input.rowHeight > 0 ? input.rowHeight : DEFAULT_ACTIVITY_ROW_HEIGHT
  const availableHeight = input.rightColumnHeight - input.topChromeHeight - input.bottomChromeHeight

  if (availableHeight <= 0) {
    return { limit: minItems, rowGap: baseGap }
  }

  const rawFit = Math.floor((availableHeight + baseGap) / (rowHeight + baseGap))
  const limit = Math.max(minItems, rawFit)

  if (rawFit < minItems || limit <= 1 || input.totalItems === undefined || input.totalItems < limit) {
    return { limit, rowGap: baseGap }
  }

  const usedHeight = limit * rowHeight + (limit - 1) * baseGap
  const slack = availableHeight - usedHeight
  if (slack <= 0) {
    return { limit, rowGap: baseGap }
  }

  const extraGap = Math.min(MAX_ACTIVITY_EXTRA_GAP, slack / (limit - 1))
  const rowGap = Math.floor((baseGap + extraGap) * 10) / 10
  return { limit, rowGap }
}
