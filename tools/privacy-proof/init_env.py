"""Write new Linux Compose credentials to a private file. Never start, upgrade or rekey a site."""
import argparse
import os
from pathlib import Path
import re
import secrets


def settings(admin, receipt=None):
    if not re.fullmatch(r'[A-Za-z0-9_.+-]{1,64}@[A-Za-z0-9.-]{1,180}\.[A-Za-z]{2,32}',admin):
        raise ValueError('supply the new administrator email address')
    config = {
        'POSTGRES_PASSWORD': secrets.token_hex(32),
        'REDIS_PASSWORD': secrets.token_hex(32),
        'JWT_SECRET': secrets.token_hex(32),
        'TOTP_ENCRYPTION_KEY': secrets.token_hex(32),
        'ADMIN_EMAIL': admin,
        'ADMIN_PASSWORD': 'Aa7-'+secrets.token_hex(24),
        'SUB2REDACT_PORT':'18080',
    }
    if receipt is not None:
        from compose_runtime import Failure, read_receipt
        try:
            proof = read_receipt(receipt)
        except Failure:
            raise ValueError('expected a local functional image receipt') from None
        name = str(receipt.resolve(strict=True))
        if proof.get('release_image') is not True or any(char in name for char in "'\n\r:$\\"):
            raise ValueError('use an unmodified container receipt in a simple Linux path')
        config['SUB2REDACT_VERSION']='check-'+proof['build']['commit']
        config['SUB2REDACT_RECEIPT_FILE']="'"+name+"'"
    return config


def write_env(output, admin, receipt=None):
    if os.name != 'posix':
        raise ValueError('run on the Linux deployment host')
    if not output.is_absolute() or not output.parent.is_dir():
        raise ValueError('choose an absolute filename in an existing private directory')
    base = output.parent.resolve(strict=True)
    if base.is_relative_to(Path(__file__).resolve().parents[2]) or base.stat().st_mode & 0o077:
        raise ValueError('use a separate private directory outside the checkout with mode 0700')
    config=settings(admin,receipt)
    # Never overwrite even an empty file or a dangling symlink.
    descriptor=os.open(output,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
    with os.fdopen(descriptor,'w',encoding='utf8',newline='\n') as stream:
        for key,value in config.items():
            stream.write(key+'='+value+'\n')
        stream.flush()
        os.fsync(stream.fileno())


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('output',type=Path)
    parser.add_argument('--admin',required=True)
    parser.add_argument('--receipt',type=Path)
    args=parser.parse_args()
    try:
        write_env(args.output,args.admin,args.receipt)
    except FileExistsError:
        parser.exit(1,'Existing settings preserved. Do not generate new keys for an upgrade.\n')
    except (ValueError,OSError,KeyError,RuntimeError,TypeError):
        parser.exit(1,'Could not create settings. Check the private directory, email and receipt.\n')
    print('New private environment file created. Back it up before the first start.')
