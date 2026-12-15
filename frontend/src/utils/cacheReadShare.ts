// Usage logs already split prompt tokens into non-cached input, writes and reads.
export function cacheReadPercent(input: number, writes: number, reads: number): number | null {
  if (![input, writes, reads].every(value => Number.isFinite(value) && value >= 0)) return null
  const total = input + writes + reads
  return total > 0 ? (reads / total) * 100 : null
}
