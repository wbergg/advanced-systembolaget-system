const DAY = 24 * 60 * 60 * 1000

/**
 * Whole days until a product goes on sale, 0 if it already has. The date part is
 * read as a local calendar day, so a launch counts from midnight.
 */
export function daysUntilRelease(launchDate: string | undefined, now = new Date()): number {
  const match = /^(\d{4})-(\d{2})-(\d{2})/.exec(launchDate ?? '')
  if (!match) return 0
  // Compare in UTC so a daylight saving change can't shift the day count.
  const launch = Date.UTC(+match[1]!, +match[2]! - 1, +match[3]!)
  const today = Date.UTC(now.getFullYear(), now.getMonth(), now.getDate())
  return Math.max(0, Math.round((launch - today) / DAY))
}

/** "Tomorrow", "In 5 days", "11 Jan" or "11 Jan 2028"; empty once released. */
export function releaseText(launchDate: string | undefined, now = new Date()): string {
  const days = daysUntilRelease(launchDate, now)
  if (days === 0) return ''
  if (days === 1) return 'Tomorrow'
  if (days <= 7) return `In ${days} days`
  return formatDate(launchDate!, { day: 'numeric', month: 'short', ...(days > 300 && { year: 'numeric' }) })
}

export function formatDate(launchDate: string, options: Intl.DateTimeFormatOptions): string {
  return new Date(launchDate.slice(0, 10) + 'T00:00:00Z').toLocaleDateString('en-GB', { ...options, timeZone: 'UTC' })
}
