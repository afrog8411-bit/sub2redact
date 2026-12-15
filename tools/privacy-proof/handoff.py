"""Single-writer Linux cutover. No request replay and no automatic unprotected fallback."""
import argparse
import contextlib
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import secrets
import socket
import subprocess
import sys
import time

import migration_audit as audit


class Failure(Exception):
    pass


def require(value, reason):
    if not value:
        raise Failure(reason)


def digest(path):
    with path.open('rb') as src:
        return hashlib.file_digest(src,'sha256').hexdigest()


class LocalControl(http.client.HTTPConnection):
    def __init__(self, path):
        super().__init__('localhost', timeout=6)
        self.path = path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(str(self.path))


def control(path, operation='status'):
    with contextlib.closing(LocalControl(path)) as client:
        client.request('GET' if operation == 'status' else 'POST','/'+operation)
        reply=client.getresponse()
        require(reply.status==200, 'control request failed')
        return json.loads(reply.read(4096))


def public(port, path):
    with contextlib.closing(http.client.HTTPConnection('127.0.0.1',port,timeout=3)) as conn:
        conn.request('GET',path)
        reply=conn.getresponse()
        if reply.status!=200:
            return None
        return json.loads(reply.read(4096))


def ready(port, sha):
    deadline=time.monotonic()+60
    while time.monotonic()<deadline:
        try:
            if public(port,'/health') == {'status':'ok'}:
                build=public(port,'/api/v1/privacy/build')
                require(build and build.get('code')==0 and build['data']['binary_sha256']==sha,
                        'protected build digest mismatch')
                return build['data']
        except OSError:
            pass
        time.sleep(.2)
    raise Failure('backend readiness timeout')


def point(link, target):
    # Only replace the selected symlink, never the executable or data directory.
    require(link.is_symlink(), 'current must be a symbolic link')
    temporary=link.with_name('.handoff-'+secrets.token_hex(12))
    temporary.symlink_to(target)
    try:
        os.replace(temporary,link)
    finally:
        temporary.unlink(missing_ok=True)


def switch(link, target, expected, ctl, service, sql, *, drain=180, first=False,
           active_ws=False, on_paused=None):
    """Serialize writers and compare both sides of the frozen database."""
    import fcntl
    with os.fdopen(os.open(link.parent/'.handoff.lock',os.O_RDWR|os.O_CREAT|os.O_NOFOLLOW,0o600),'r+b') as guard:
        try:
            fcntl.flock(guard,fcntl.LOCK_EX|fcntl.LOCK_NB)
        except BlockingIOError:
            raise Failure('another deployment is active') from None
        state=control(ctl)
        require(not state['paused'],'gate is already paused; reconcile previous operation')
        port=state['target_port']
        require(link.is_symlink(),'current must be a symbolic link')
        old=link.resolve(strict=True)
        target=target.resolve(strict=True)
        require(target.is_file() and os.access(target,os.X_OK) and target!=old and
                digest(target)==expected,'candidate path or SHA-256 mismatch')
        prior=digest(old)
        service.confirm(old)
        if not first:
            ready(port,prior)
        require(not (active_ws and first),'unmodified upstream cannot drain active sockets')
        # Check compatibility before pausing traffic. Repeat after the last
        # writer exits to include any newly settled usage.
        secret=secrets.token_bytes(32)
        prior_stage='before' if first else 'after'
        require(audit.snapshot(sql,secret)['stage']==prior_stage,'wrong baseline')
        started=time.monotonic()
        control(ctl,'pause')
        if on_paused:
            on_paused()
        while True:
            state=control(ctl)
            require(state['paused'] and state['target_port']==port,'gate changed')
            if not state['active'] and (active_ws or not state['streams']):
                break
            if time.monotonic()-started>=drain:
                # The old process was never stopped or changed.
                service.confirm(old)
                control(ctl,'resume')
                raise Failure('drain exceeded deadline; previous version retained')
            time.sleep(.05)
        service.stop()
        require(service.stopped(),'old process still running; gate paused')
        before=audit.snapshot(sql,secret)
        require(before['stage']==prior_stage,'baseline changed during drain')
        require(link.resolve(strict=True)==old and digest(target)==expected,'release changed')
        point(link,target)
        def launch(path,sha):
            service.start()
            build=ready(port,sha)
            service.confirm(path)
            state=control(ctl)
            require(state['paused'] and not state['active'] and not state['streams']
                    and state['target_port']==port,'entry is not isolated')
            after=audit.snapshot(sql,secret)
            audit.verify(before,after)
            if audit.OCR_MIGRATION in after['migrations']:
                # An older server ignores this persisted opt-in. Never route
                # protected uploads there, including during automatic rollback.
                disabled=audit.read(sql,"SELECT to_json(NOT EXISTS (SELECT 1 FROM public.privacy_key_policy WHERE image_ocr))")
                require(disabled is True or build.get('image_ocr_available') is True,
                        'existing keys require image OCR; gate paused')
            return after
        try:
            after=launch(target,expected)
        except Exception:
            # Never resume the unprotected upstream after partial migration.
            # Do not undo migrations or delete any data.
            if not service.stopped():
                service.stop()
            require(service.stopped(),'candidate stop failed; gate paused')
            if first:
                raise Failure('initial migration failed; gate remains paused') from None
            require(digest(old)==prior,'rollback artifact changed; gate paused')
            point(link,old)
            launch(old,prior)
            control(ctl,'resume')
            raise Failure('candidate rejected; verified previous protected version restored') from None
        control(ctl,'resume')
        return dict(previous_sha256=prior, current_sha256=expected,
                    before=len(before['migrations']),after=len(after['migrations']),
                    tables=len(before['tables']),matched=True,
                    pause_ms=round((time.monotonic()-started)*1000,2))


class Systemd:
    def __init__(self, unit):
        require(re.fullmatch(r'[a-zA-Z0-9][a-zA-Z0-9_.@-]*\.service',unit),'invalid systemd unit')
        self.unit=unit

    def run(self, *args):
        return subprocess.run(['systemctl',*args,self.unit],capture_output=True,check=True,
                              text=True,timeout=3900).stdout.strip()

    def confirm(self, program):
        pid=int(self.run('show','--property=MainPID','--value'))
        require(pid>1 and Path('/proc',str(pid),'exe').samefile(program),'unexpected service process')

    def stopped(self):
        return self.run('show','--property=MainPID','--value')=='0' and self.run(
            'show','--property=ActiveState','--value') in ('inactive','failed')

    def start(self):
        self.run('start')

    def stop(self):
        self.run('stop')
        require(self.run('show','--property=Result','--value')=='success','unclean service exit; gate paused')


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    for arg in ('current','target','control'):
        parser.add_argument('--'+arg,type=Path,required=True)
    parser.add_argument('--unit',required=True)
    parser.add_argument('--sha256',required=True)
    parser.add_argument('--from-upstream',action='store_true')
    parser.add_argument('--drain-websockets',action='store_true',
                        help='allow the running RC12+ process to finish active WS turns and send restart notices')
    parser.add_argument('--drain',type=int,default=180)
    args=parser.parse_args()
    require(1<=args.drain<=3600 and all(p.is_absolute() for p in (args.current,args.target,args.control)),
            'absolute paths and a bounded drain deadline required')
    require(os.environ.get('PGDATABASE') or os.environ.get('PGSERVICE'),'select audit database explicitly')
    with audit.psql_session() as sql:
        print(json.dumps(switch(args.current,args.target,args.sha256,args.control,Systemd(args.unit),
                                sql,drain=args.drain,first=args.from_upstream,active_ws=args.drain_websockets)))



if __name__=='__main__':
    try:
        main()
    except Exception as error:
        sys.exit('Cutover stopped. '+(str(error) if isinstance(error,Failure) else type(error).__name__)+
                 ' Check gate and service state before retrying.')
