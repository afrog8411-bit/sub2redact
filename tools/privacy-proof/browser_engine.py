"""Choose a clean, headless test browser. Never attach to an existing browser profile."""
import os
from pathlib import Path


def browser_options():
    exe=os.getenv('PRIVACY_CHROMIUM_EXE','')
    if not exe:
        return {'channel':'msedge'}
    path=Path(exe)
    if not path.is_absolute() or not path.is_file() or path.name.lower() not in (
            'chrome-headless-shell.exe','chrome-headless-shell','headless_shell','headless_shell.exe'):
        raise ValueError('provide an installed Playwright Chromium headless shell')
    return {'executable_path':str(path.resolve(strict=True))}


def start_browser(playwright, options):
    return playwright.chromium.launch(**options,headless=True,args=[
        '--disable-background-networking','--no-proxy-server',
        '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1'])


def browser_label(options):
    return 'edge' if 'channel' in options else 'chromium-headless-shell'
