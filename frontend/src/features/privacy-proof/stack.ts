import type receipt from './stack.json'
import type evidence from './evidence.json'
import { isCommit, isSha256, isTestTime } from './build'

const requiredCases = ['chat_json', 'chat_sse', 'responses_to_chat', 'messages_to_chat', 'tool_result_chat', 'explicit_block_no_egress']

export function completeMagpieCheck(report: Partial<typeof evidence> | null | undefined) {
  return report?.schema === 'privacy-proof/receipt-v1' && report.environment === 'isolated_synthetic' &&
    isTestTime(report.run_at_utc) && isCommit(report.software?.sub2api_commit) &&
    typeof report.software.magpie_version === 'string' && /^\d+\.\d+\.\d+$/.test(report.software.magpie_version) &&
    report.egress?.status === 'passed' && report.egress.observation_point === 'loopback_mock_chat_completions' &&
    Array.isArray(report.egress.cases) && requiredCases.every(test => report.egress?.cases.includes(test))
}

export function completeStackCheck(report: Partial<typeof receipt> | null | undefined) {
  return report?.schema === 'sub2redact-stack-v1' && report.environment === 'isolated_synthetic' &&
    isTestTime(report.tested_utc) && isSha256(report.executable_sha256) &&
    report.markers_absent === true && Array.isArray(report.storage) &&
    ['stdout_stderr', 'pg_dump', 'redis_rdb', 'redis_aof'].every(key => report.storage?.includes(key)) &&
    report.initial_batch?.users === 2 && report.initial_batch.masked === 9 && report.initial_batch.blocked === 1 &&
    report.initial_batch.usage_rows === 9 && report.retry?.attempts === 2 && report.retry.usage_rows === 1 &&
    report.claude_sse === true && report.codex_sse === true && report.codex_goal === true &&
    report.claude_read === true && report.claude_edit === true && report.policy_checked === true && report.panel_checked === true &&
    report.tool_replay === true && report.enhanced_available === true && report.migrations === 310 &&
    report.update_guard === true && report.redis_fsync === 'everysec' &&
    report.backup?.migrations === report.migrations && report.backup.usage === 37 && report.backup.policies === 1 &&
    report.backup.stats_rows === 4 && report.backup.policy_digest_matched === true && report.backup.usage_digest_matched === true &&
    report.proxy?.version === '1.28.2' && report.proxy.forwarded === 1 && report.proxy.access_rows === 7 &&
    report.proxy.error_log_checked === true && report.proxy.outage_logged === true && report.proxy.markers_absent === true &&
    Array.isArray(report.proxy.statuses) && report.proxy.statuses.includes(502) &&
    report.rollback?.enhanced_version === 1 && report.rollback.scoped_words === true &&
    report.rollback.stale_write_status === 409 && report.rollback.policy_db_failure_status === 503 &&
    report.rollback.policy_db_failure_forwarded === 0
}
