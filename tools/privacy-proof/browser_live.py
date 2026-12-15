"""Exercise the embedded UI of stack_smoke's disposable, loopback-only service."""
from contextlib import closing
from http.client import HTTPConnection
import json
import os
from pathlib import Path
import re
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


BUILD = '/api/v1/privacy/build'
POLICIES = '/api/v1/privacy/policies'
SUMMARY = '/api/v1/privacy/summary'
CARD = 'section[aria-labelledby="policy-title"]'
MODES = {'standard': '标准', 'enhanced': '增强'}


def _require(ok):
    if not ok:
        raise ValueError()


def _session(port, token):
    # Direct HTTPConnection never follows redirects or uses a configured HTTP proxy.
    with closing(HTTPConnection('127.0.0.1', port, timeout=10)) as client:
        client.request('GET', '/api/v1/auth/me', headers={'Authorization': 'Bearer ' + token})
        response = client.getresponse()
        _require(response.status == 200)
        body = json.loads(response.read())
    user = body['data']
    _require(body['code'] == 0 and user['role'] == 'user' and user['email'] == 'user@example.invalid')
    return user


def _data(response):
    _require(response.status == 200 and 'no-store' in response.headers.get('cache-control', ''))
    body = response.json()
    _require(body['code'] == 0)
    return body['data']


def _fits(page, width):
    _require(page.evaluate('document.documentElement.scrollWidth') <= width)


def _capture(page, selector, name, user, token):
    folder = os.getenv('PRIVACY_UI_ARTIFACTS')
    if not folder:
        return
    element = page.locator(selector)
    text = element.inner_text()
    _require(not any(s and s in text for s in ('@', 'sk-', token, user.get('username'), user['email'])))
    # A sticky header, toast or account menu must not overlap the approved area.
    style = ('body * {visibility:hidden !important} ' +
             selector + ', ' + selector + ' * {visibility:visible !important}')
    output = Path(folder)
    output.mkdir(parents=True, exist_ok=True)
    element.screenshot(path=output / (name + '.png'), style=style, animations='disabled')


def _proof(page, origin, expected):
    with page.expect_response(origin + BUILD) as pending:
        page.goto(origin + '/privacy-proof')
    response = pending.value
    request = response.request
    _require(request.method == 'GET' and request.post_data is None)
    _require({'authorization', 'cookie', 'referer', 'x-api-key'}.isdisjoint(request.all_headers()))
    data = _data(response)
    _require(data == expected and data['receipt_match'] is expected['receipt_match'])
    build = page.locator('section[aria-labelledby="build-heading"]')
    expect(build).to_contain_text('本站线上启用状态未知')
    expect(build).to_contain_text('服务端自报')
    expect(build).to_contain_text(expected['binary_sha256'])
    expect(build.locator('a')).to_have_attribute(
        'href', 'https://github.com/afrog8411-bit/sub2redact/commit/' + expected['commit'])
    expect(build.locator('a')).to_contain_text(expected['commit'])
    if expected['receipt_match']:
        expect(build).to_contain_text('服务端自报 · 隔离验单摘要匹配')
        expect(build).not_to_contain_text('版本 · 未核验')
        expect(build.locator('time')).to_have_attribute('datetime', expected['tested_utc'])
        expect(build.locator('time')).to_have_text(expected['tested_utc'])
    else:
        expect(build).to_contain_text('版本 · 未核验')
        expect(build).not_to_contain_text('隔离验单摘要匹配')
        expect(build.locator('time')).to_have_count(0)
    expect(page.locator('#stack-heading')).to_contain_text('RC9 历史验单')


def _summary(page, data):
    daily = data['daily']
    _require(len(daily) == len({row['date'] for row in daily}) == 7)
    _require(data['checked'] > 0 and data['masked'] > 0 and data['blocked'] > 0)
    expect(page.get_by_text('我的脱敏记录 · 近 7 天（UTC）')).to_be_visible()
    totals = page.locator('main dl dd')
    expect(totals).to_have_count(5)
    for index, metric in enumerate(('checked', 'masked', 'blocked', 'items')):
        _require(sum(row[metric] for row in daily) == data[metric])
        expect(totals.nth(index)).to_have_text(f"{data[metric]:,}")
    tables = page.locator('main table')
    expect(tables).to_have_count(2)
    _require(len(data['protocols']) > 0)
    expect(tables.first.locator('tbody tr')).to_have_count(len(data['protocols']))
    expect(tables.last.locator('tbody th')).to_have_text([row['date'] for row in daily])
    expect(tables.last.locator('tbody td:first-of-type')).to_have_text([f"{row['checked']:,}" for row in daily])


def _selected(page, kid, mode):
    card = page.locator(CARD)
    expect(card.locator('li')).to_have_count(1)
    expect(card.locator(f'#policy-{kid}')).to_have_text(f'smoke #{kid}')
    group = card.locator(f'[role="group"][aria-labelledby="policy-{kid}"]')
    for value, label in MODES.items():
        button = group.get_by_role('button', name=label, exact=True)
        expect(button).to_have_attribute('aria-pressed', 'true' if value == mode else 'false')
        if value != mode:
            expect(button).to_be_enabled()
    expect(card.locator('[role="alert"]')).to_have_count(0)


def _open_policy(page, kid, mode, version, navigate):
    # Axios adds the browser timezone to GETs. Check the path independently of that query.
    with page.expect_response(lambda r: urlsplit(r.url).path == POLICIES) as policies, \
         page.expect_response(lambda r: urlsplit(r.url).path == SUMMARY) as summary:
        navigate()
    data = _data(policies.value)
    _require(data['enhanced_available'] is True)
    target = [key for key in data['keys'] if key['id'] == kid]
    _require(target == [dict(id=kid, name='smoke', mode=mode, version=version)])
    _selected(page, kid, mode)
    _summary(page, _data(summary.value))


def verify(port, token, kid, app_sha, commit, tested_utc):
    """Start at standard v2. Each viewport saves enhanced then restores standard."""
    stage = 'fixture'
    try:
        _require(type(port) is int and 0 < port <= 65535 and type(kid) is int and kid > 0)
        _require(re.fullmatch('[0-9a-f]{64}', app_sha) and re.fullmatch('[0-9a-f]{40}', commit))
        origin = f'http://127.0.0.1:{port}'
        expected = dict(binary_sha256=app_sha, commit=commit, tested_utc=tested_utc, receipt_match=bool(tested_utc))
        stage = 'session'
        user = _session(port, token)
        storage = dict(cookies=[], origins=[dict(origin=origin, localStorage=[
            dict(name='auth_token', value=token), dict(name='auth_user', value=json.dumps(user))])])
        failures = []
        writes = []
        version = 2
        widths = [360, 1440]
        save_url = origin + POLICIES + '/' + str(kid)

        def restrict(route):
            request = route.request
            if not request.url.startswith(origin + '/'):
                return route.abort()
            if request.method == 'PUT':
                if request.url != save_url:
                    failures.append('unexpected write')
                    return route.abort()
                writes.append(request.method)
            return route.continue_()

        stage = 'Edge launch'
        with sync_playwright() as pw:
            browser = pw.chromium.launch(channel='msedge', headless=True, args=[
                '--disable-background-networking', '--no-proxy-server',
                '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1'])
            for width in widths:
                stage = f'{width} context'
                ctx = browser.new_context(locale='zh-CN', viewport=dict(width=width, height=900),
                                          storage_state=storage, service_workers='block', accept_downloads=False)
                ctx.route('**/*', restrict)
                ctx.route_web_socket('**/*', lambda ws: ws.close())
                page = ctx.new_page()
                page.set_default_timeout(10000)
                page.on('pageerror', lambda _: failures.append('page error'))
                stage = f'{width} public proof'
                _proof(page, origin, expected)
                _fits(page, width)
                _capture(page, 'main', f'proof-{width}', user, token)

                stage = f'{width} keys'
                page.goto(origin + '/keys')
                target = page.locator(f'a[href="/privacy?key_id={kid}"]').first
                expect(target).to_contain_text('服务端脱敏 · 标准')
                _fits(page, width)
                stage = f'{width} initial policy and summary'
                _open_policy(page, kid, 'standard', version, target.click)
                expect(page).to_have_url(origin + f'/privacy?key_id={kid}')
                _fits(page, width)
                for mode in ('enhanced', 'standard'):
                    stage = f'{width} save {mode}'
                    with page.expect_response(save_url) as saved:
                        page.locator(CARD).get_by_role('button', name=MODES[mode], exact=True).click()
                    request = saved.value.request
                    _require(request.method == 'PUT' and request.post_data_json == dict(mode=mode, version=version))
                    version += 1
                    _require(_data(saved.value) == dict(id=kid, name='smoke', mode=mode, version=version))
                    _selected(page, kid, mode)
                    stage = f'{width} reload {mode}'
                    _open_policy(page, kid, mode, version, page.reload)
                    _fits(page, width)
                    _capture(page, CARD, f'policy-{mode}-{width}', user, token)
                ctx.close()
                _require(not failures)
            browser.close()
        _require(version == 6 and len(writes) == 4)
        return dict(widths=widths, policy_version=version, receipt_match=expected['receipt_match'],
                    summary_days=7, writes=len(writes), last_mode='standard')
    except Exception as exc:
        # Playwright errors may contain DOM text, request data or account details.
        raise RuntimeError(f'Live browser check failed at {stage} ({type(exc).__name__})') from None
