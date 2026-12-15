"""Run after Vite build with Python Playwright and a clean headless browser. Synthetic APIs only."""
import json
from pathlib import Path
import mimetypes
from urllib.parse import urlsplit
from playwright.sync_api import sync_playwright, expect
from browser_engine import browser_options, start_browser

root = Path(__file__).resolve().parents[2] / 'backend/internal/web/dist'
user = dict(id=18, role='user', email='synthetic@example.invalid', username='fixture', balance=10, concurrency=2, status='active')
build_url = 'http://127.0.0.1/api/v1/privacy/build'
rc9 = json.loads(Path(__file__).with_name('rc9-outage.json').read_bytes())
running = dict(commit='a' * 40, binary_sha256='b' * 64, receipt_match=False, tested_utc='')

# Playwright routing disables the browser cache. Observe the API's actual Fetch options
# as well as the outgoing headers so routing alone cannot make the no-store check pass.
observe_fetch = """
(() => {
  const original = window.fetch
  window.proofRequests = []
  window.fetch = function(input, init) {
    const url = new URL(input instanceof Request ? input.url : input, location.href)
    if (url.pathname === '/api/v1/privacy/build') {
      const req = new Request(input, init)
      window.proofRequests.push([req.credentials, req.cache, req.redirect, req.referrerPolicy])
    }
    return original.apply(this, arguments)
  }
})()
"""


def check_public_proof(page, width, report, *, matched=False):
    with page.expect_response(build_url) as pending:
        page.goto('http://127.0.0.1/privacy-proof')
    response = pending.value
    assert response.json() == dict(code=0, data=report, message='ok')
    assert response.ok and response.request.method == 'GET' and response.request.post_data is None
    assert {'authorization', 'cookie', 'referer', 'x-api-key'}.isdisjoint(response.request.all_headers())
    assert page.evaluate('window.proofRequests') == [['omit', 'no-store', 'error', 'no-referrer']]
    page.get_by_text('站长的隐私承诺').wait_for()
    assert page.locator('a[href="https://github.com/yetone/Magpie/releases/latest"]').is_visible()
    build = page.locator('section[aria-labelledby="build-heading"]')
    expect(build).to_contain_text('本站程序 · 服务端自报')
    expect(build).to_contain_text('本站线上启用状态未知')
    expect(build).to_contain_text('无法确认生产配置')
    expect(build).to_contain_text('无法证明你的请求实际经过了脱敏')
    if report:
        # Logged-in visitors have both credentials available. Neither belongs in this request.
        assert page.evaluate('localStorage.getItem("auth_token") === "synthetic"')
        assert page.evaluate('document.cookie.includes("proof_fixture=synthetic")')
        expect(build).to_contain_text(report['binary_sha256'])
        source = build.locator('a')
        expect(source).to_have_attribute('href', 'https://github.com/afrog8411-bit/sub2redact/commit/' + report['commit'])
        expect(source).to_have_attribute('rel', 'noopener noreferrer')
        expect(source).to_contain_text(report['commit'])
    else:
        expect(build.locator('dl, a')).to_have_count(0)
    if matched:
        expect(build).to_contain_text('服务端自报 · 隔离验单摘要匹配')
        expect(build).to_contain_text('启动时')
        expect(build.locator('time')).to_have_attribute('datetime', report['tested_utc'])
        expect(build.locator('time')).to_have_text(report['tested_utc'])
        expect(build).not_to_contain_text('版本 · 未核验')
    else:
        expect(build).to_contain_text('版本 · 未核验')
        expect(build).not_to_contain_text('隔离验单摘要匹配')
        expect(build.locator('time')).to_have_count(0)
    expect(build).not_to_contain_text(rc9['executable_sha256'])
    expect(page.get_by_text('独立 Magpie 入口 · 历史模拟验单')).to_be_visible()
    expect(page.get_by_text('生产整栈 · 未检查')).to_be_visible()
    history = page.locator('section[aria-labelledby="stack-heading"]')
    expect(history).to_contain_text('RC9 历史验单')
    history.locator('summary').click()
    expect(history.get_by_text(rc9['executable_sha256'])).to_be_visible()
    expect(history.get_by_text(rc9['tested_utc'])).to_be_visible()
    assert page.evaluate('document.documentElement.scrollWidth') <= width


with sync_playwright() as pw:
    browser = start_browser(pw,browser_options())
    for width in (360, 1440):
        ctx = browser.new_context(locale='zh-CN', viewport=dict(width=width, height=900), service_workers='block')
        page = ctx.new_page()
        page.set_default_timeout(4500)
        page.add_init_script(observe_fetch)
        build_reply = {}
        errors = []
        page.on('pageerror', lambda e: errors.append(str(e)[:80]))
        policy = dict(id=12, name='Demo-' + 'test' * 22, version=0, mode='standard')
        sibling = dict(policy, id=11)
        writes = []
        rows = [dict(id=k['id'], user_id=user['id'], name=k['name'], key='synthetic-secret-'+str(k['id']),
                     status='active', group_id=None, quota=0, quota_used=0, ip_whitelist=[], ip_blacklist=[],
                     current_concurrency=0, created_at='2026-12-14T17:00:00Z', updated_at='2026-12-14T17:00:00Z',
                     rate_limit_5h=0, rate_limit_1d=0, rate_limit_7d=0)
                for k in (sibling, policy)]


        def route(r):
            url = urlsplit(r.request.url)
            path = url.path
            if url.hostname != '127.0.0.1':
                return r.abort()
            if path.startswith('/api/'):
                data = {}
                if path == '/api/v1/privacy/build':
                    data = build_reply
                if path.endswith('/auth/me'):
                    data = user
                if path.endswith('/keys'):
                    data = dict(items=rows, page=1, page_size=20, total=2, pages=1)
                if path.endswith('/groups/available'):
                    data = []
                if path.endswith('/usage/dashboard/api-keys-usage'):
                    data = dict(stats={})
                if path.endswith('/privacy/summary'):
                    data = dict(checked=0, masked=0, blocked=0, items=0, avg_ms=0, protocols=[], daily=[])
                if path.endswith('/privacy/policies'):
                    data = dict(keys=[sibling, policy], enhanced_available=True)
                if path.endswith('/privacy/policies/12') and r.request.method == 'PUT':
                    writes.append(r.request.post_data_json)
                    policy.update(mode='enhanced', version=1)
                    data = policy
                return r.fulfill(json=dict(code=0, data=data, message='ok'))
            file = root / ('index.html' if path in ['/keys', '/privacy-proof', '/privacy', '/login', '/home', '/'] else path.lstrip('/'))
            if not file.is_file() or root not in file.resolve().parents:
                return r.abort()
            return r.fulfill(path=file, content_type='text/javascript' if file.suffix == '.js' else mimetypes.guess_type(str(file))[0])
        ctx.route('**/*', route)
        check_public_proof(page, width, build_reply)
        page.evaluate('user=>{localStorage.setItem("auth_token","synthetic");localStorage.setItem("auth_user",JSON.stringify(user))}', user)
        ctx.add_cookies([dict(name='proof_fixture', value='synthetic', url='http://127.0.0.1/')])
        # A known binary may have no valid operator receipt. A match flag without a
        # test time must not upgrade it. Only the last simulated response is complete.
        for build_reply, matched in [
            (running, False),
            (dict(running, receipt_match=True), False),
            (dict(running, receipt_match=True, tested_utc='2026-12-15T03:04:05.123456789+00:00'), True)
        ]:
            check_public_proof(page, width, build_reply, matched=matched)
        assert not errors, errors
        page.goto('http://127.0.0.1/keys')
        target = page.locator('a[href="/privacy?key_id=12"]').first
        other = page.locator('a[href="/privacy?key_id=11"]').first
        expect(target).to_contain_text('服务端脱敏 · 标准')
        expect(other).to_contain_text('服务端脱敏 · 标准')
        assert 'synthetic-secret-12' not in page.locator('body').inner_text()
        target.click()
        expect(page).to_have_url('http://127.0.0.1/privacy?key_id=12')
        expect(page.locator('#policy-12')).to_be_visible()
        expect(page.locator('#policy-11')).to_have_count(0)
        page.get_by_text('近 7 天没有检测记录。').wait_for()
        btn = page.locator('[aria-labelledby="policy-12"] button').last
        btn.click()
        expect(btn).to_have_attribute('aria-pressed', 'true')
        assert btn.get_attribute('aria-pressed') == 'true' and writes == [dict(mode='enhanced', version=0)] and (not errors)
        assert page.evaluate('document.documentElement.scrollWidth') <= width
        page.get_by_text('查看全部密钥').click()
        expect(page.locator('#policy-11')).to_be_visible()
        expect(page.locator('[aria-labelledby="policy-11"] button').first).to_have_attribute('aria-pressed','true')
        page.goto('http://127.0.0.1/keys')
        expect(target).to_contain_text('服务端脱敏 · 增强')
        expect(other).to_contain_text('服务端脱敏 · 标准')
        page.goto('http://127.0.0.1/privacy?key_id=98765')
        page.get_by_text('找不到此密钥。请返回密钥列表重新选择。').wait_for()
        expect(page.locator('[id^="policy-"][id$="12"]')).to_have_count(0)
        assert not errors, errors
        print('verified privacy proof and policy switch at width', width)
        ctx.close()
    browser.close()
