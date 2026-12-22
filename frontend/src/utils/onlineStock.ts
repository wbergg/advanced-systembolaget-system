import type { OnlineStock } from '../api/client'

const reasons: Record<string, { short: string; long: string }> = {
  NotSaleStarted: { short: 'Not yet', long: 'Not released yet' },
  TemporaryOutOfStock: { short: 'Out', long: 'Temporarily out of stock' },
  OrderStockBalanceZero: { short: 'Out', long: 'Temporarily out of stock' },
  SupplierTemporaryNotAvailable: { short: 'Out', long: 'Temporarily out of stock at the supplier' },
  SupplierNotAvailable: { short: 'Gone', long: 'No longer available from the supplier' },
  OutOfStockOnline: { short: 'Gone', long: 'Discontinued online' },
}

/** `short` fits a table cell, `long` is a full description. */
export function describeStock(s: OnlineStock | undefined): { short: string; long: string; orderable: boolean } {
  if (!s) return { short: '–', long: 'Unknown', orderable: false }
  if (s.reason) return { ...(reasons[s.reason] ?? { short: 'No', long: 'Not orderable online' }), orderable: false }
  if (s.fromSupplier) return { short: 'Supplier', long: 'Ships from the supplier, quantity not published', orderable: true }
  if (s.stock) return { short: String(s.stock), long: `${s.stock} available`, orderable: true }
  return { short: '–', long: 'Unknown', orderable: false }
}
