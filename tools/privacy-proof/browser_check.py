"""Run after Vite build with Python Playwright and Edge. Synthetic APIs only."""
from pathlib import Path
import json, mimetypes
from urllib.parse import urlsplit
from playwright.sync_api import sync_playwright, expect
root = Path(__file__).resolve().parents[2] / 'backend/internal/web/dist'
user = dict(id=18, role='user', email='synthetic@example.invalid', username='fixture', balance=10, concurrency=2, status='active')
with sync_playwright() as pw:
    browser = pw.chromium.launch(channel='msedge', headless=True)
    for width in (360, 1440):
        ctx = browser.new_context(locale='zh-CN', viewport=dict(width=width, height=900), service_workers='block')
        page = ctx.new_page()
        page.set_default_timeout(4500)
        errors = []
        page.on('pageerror', lambda e: errors.append(str(e)[:80]))
        policy = dict(id=12, name='Demo-' + 'test' * 22, version=0, mode='standard')
        writes = []

        def route(r):
            url = urlsplit(r.request.url)
            path = url.path
            if url.hostname != '127.0.0.1':
                return r.abort()
            if path.startswith('/api/'):
                data = {}
                if path.endswith('/auth/me'):
                    data = user
                if path.endswith('/privacy/summary'):
                    data = dict(checked=0, masked=0, blocked=0, items=0, avg_ms=0, protocols=[], daily=[])
                if path.endswith('/privacy/policies'):
                    data = dict(keys=[policy], enhanced_available=True)
                if path.endswith('/privacy/policies/12') and r.request.method == 'PUT':
                    writes.append(r.request.post_data_json)
                    policy.update(mode='enhanced', version=1)
                    data = policy
                return r.fulfill(json=dict(code=0, data=data, message='ok'))
            file = root / ('index.html' if path in ['/privacy-proof', '/privacy', '/login', '/home', '/'] else path.lstrip('/'))
            if not file.is_file() or root not in file.resolve().parents:
                return r.abort()
            return r.fulfill(path=file, content_type='text/javascript' if file.suffix == '.js' else mimetypes.guess_type(str(file))[0])
        ctx.route('**/*', route)
        page.goto('http://127.0.0.1/privacy-proof')
        page.get_by_text('站长的隐私承诺').wait_for()
        assert page.locator('a[href="https://github.com/yetone/Magpie/releases/latest"]').is_visible()
        assert page.evaluate('document.documentElement.scrollWidth') <= width
        page.evaluate('user=>{localStorage.setItem("auth_token","synthetic");localStorage.setItem("auth_user",JSON.stringify(user))}', user)
        page.goto('http://127.0.0.1/privacy')
        page.get_by_text('近 7 天没有检测记录。').wait_for()
        btn = page.locator('[aria-labelledby="policy-12"] button').last
        btn.click()
        expect(btn).to_have_attribute('aria-pressed', 'true')
        assert btn.get_attribute('aria-pressed') == 'true' and writes == [dict(mode='enhanced', version=0)] and (not errors)
        assert page.evaluate('document.documentElement.scrollWidth') <= width
        print('verified privacy proof and policy switch at width', width)
        ctx.close()
    browser.close()
