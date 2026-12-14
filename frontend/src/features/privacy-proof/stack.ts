import type receipt from './stack.json'

export function completeStackCheck(report: Partial<typeof receipt>) {
  return report.schema === 'sub2redact-stack-v1' && report.environment === 'isolated_synthetic' &&
    Number.isFinite(Date.parse(report.tested_utc ?? '')) && /^[a-f0-9]{64}$/.test(report.executable_sha256 ?? '') &&
    report.markers_absent === true && Array.isArray(report.storage) &&
    ['stdout_stderr', 'pg_dump', 'redis_rdb', 'redis_aof'].every(key => report.storage?.includes(key)) &&
    report.initial_batch?.users === 2 && report.initial_batch.masked === 9 && report.initial_batch.blocked === 1 &&
    report.initial_batch.usage_rows === 9 && report.retry?.attempts === 2 && report.retry.usage_rows === 1 &&
    report.claude_sse === true && report.codex_sse === true
}
