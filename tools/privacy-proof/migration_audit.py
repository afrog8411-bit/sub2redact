"""Offline write freeze required throughout both scans and migration.

Use a trusted checkout with backend sources and psql on PATH. Set PGDATABASE
(or PGSERVICE), libpq connection settings and a private PGPASSFILE. Supply the
same random 32-byte hex MIGRATION_AUDIT_SECRET in both processes. Stop writers.
Run migration_audit.py before audit.json, migrate, then run
migration_audit.py after audit.json before allowing traffic.
For an already migrated baseline use current instead of before. Use a read-only
role with full SELECT visibility. Each keyset batch uses a separate transaction.
"""
import argparse
import contextlib
import functools
import secrets
import hashlib
import hmac
import json
import os
from pathlib import Path
import re
import subprocess
import sys

BACKEND = Path(__file__).resolve().parents[2] / "backend"
MEDIA_MIGRATION = "256_privacy_media_protocols.sql"
OCR_MIGRATION = "257_privacy_image_ocr.sql"
ADDITIONS = {
    OCR_MIGRATION,
    MEDIA_MIGRATION,
    "253_group_image_account_ids.sql", "253_privacy_daily_stats.sql",
    "254_privacy_key_policy.sql", "255_privacy_policy_bootstrap.sql",
}
BATCH = 4096
# Keyset columns and minimum schema. Hash every column except explicit exclusions.
TABLES = {
    "users": ("id", "email password_hash role balance status"),
    "api_keys": ("id", "user_id key group_id status quota quota_used"),
    "groups": ("id", "name platform rate_multiplier subscription_type"),
    "accounts": ("id", "name platform credentials status"),
    "account_groups": ("account_id,group_id", "priority"),
    "user_allowed_groups": ("user_id,group_id", ""),
    "user_group_rate_multipliers": ("user_id,group_id", "rate_multiplier rpm_override"),
    "subscription_plans": ("id", "group_id name price validity_days"),
    "user_subscriptions": ("id", "user_id group_id status expires_at daily_usage_usd weekly_usage_usd monthly_usage_usd"),
    "usage_logs": ("id", "user_id api_key_id account_id model input_tokens output_tokens total_cost actual_cost"),
}
PRIVACY = {
    "privacy_daily_stats": "user_id day protocol checked masked blocked items elapsed_us",
    "privacy_key_policy": "key_id mode version",
    "privacy_policy_bootstrap": "singleton legacy_enhanced completed_at",
}
EXTENSIONS = {
    # A newly added false value must hash like an old row without the column.
    # Keep true in the fingerprint so later changes cannot pass verification.
    "privacy_key_policy": ("privacy_key_policy", "key_id",
                           "CASE WHEN to_jsonb(r)->'image_ocr' = 'false'::jsonb "
                           "THEN to_jsonb(r) - 'image_ocr' ELSE to_jsonb(r) END"),
    # Preserve the distinction between SQL NULL and JSON null.
    "groups.image_account_ids": ("groups", "id",
                                 "jsonb_build_array(id, image_account_ids IS NULL, image_account_ids)"),
}
IGNORE = {
    "users": ["last_login_at", "last_active_at"],
    "api_keys": ["last_used_at"],
    "accounts": ["last_used_at"],
    "groups": ["image_account_ids"],
}


@functools.cache
def approved():
    files = {}
    for path in (BACKEND / "migrations").glob("*.sql"):
        content = path.read_bytes().strip()
        if content:
            files[path.name] = {hashlib.sha256(content).hexdigest()}
    if len(files) != 312 or not ADDITIONS <= files.keys():
        raise ValueError("RC15 migration source set incomplete or changed")
    source = (BACKEND / "internal/repository/migrations_runner.go").read_text(encoding="utf8")
    for name, args in re.findall(r'"([^"\n]+\.sql)":\s*newMigrationChecksumCompatibilityRule\(([^)]*)\)', source):
        hashes = set(re.findall(r'"([a-f0-9]{64})"', args))
        if name in files and files[name] & hashes:
            files[name].update(hashes)
    return files


def stage_for(history):
    known = approved()
    if history.keys() == known.keys() - ADDITIONS:
        stage = "before"
    elif history.keys() in (known.keys() - {MEDIA_MIGRATION, OCR_MIGRATION},
                           known.keys() - {OCR_MIGRATION}, known.keys()):
        stage = "after"
    else:
        raise ValueError("unknown, missing or partial migrations")
    if any(digest not in known[name] for name, digest in history.items()):
        raise ValueError("incompatible migration checksum")
    return stage


def read(sql, statement):
    try:
        return json.loads(sql(
            "BEGIN READ ONLY; SET LOCAL search_path = pg_catalog; "
            "SET LOCAL row_security = off; SET LOCAL TIME ZONE 'UTC'; "
            "SET LOCAL DateStyle = 'ISO, YMD'; " + statement + "; COMMIT;"
        ))
    except Exception:
        raise ValueError("read-only database query failed") from None


def check_schema(sql, stage, has_ocr):
    names = ", ".join(f"'{n}'" for n in (*TABLES, *PRIVACY))
    columns = read(sql, f"""
        SELECT json_object_agg(relname, cols) FROM (
            SELECT c.relname, jsonb_object_agg(a.attname, t.typname) ||
                jsonb_build_object('#pk', string_agg(a.attname::text, ',' ORDER BY
                    array_position(i.indkey::smallint[], a.attnum))
                    FILTER (WHERE a.attnum = ANY(i.indkey))) cols
            FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid
            JOIN pg_type t ON t.oid=a.atttypid
            LEFT JOIN pg_index i ON i.indrelid=c.oid AND i.indisprimary AND i.indisvalid
            WHERE c.relnamespace='public'::regnamespace AND c.relkind IN ('r','p')
            AND a.attnum>0 AND NOT a.attisdropped AND c.relname IN ({names})
            GROUP BY c.relname
        ) schema_columns""") or {}
    for table, (keys, required) in TABLES.items():
        cols = columns.get(table, {})
        if (cols.get("#pk") != keys or not set(required.split()) <= cols.keys()
                or any(cols.get(k) != "int8" for k in keys.split(","))):
            raise ValueError(f"incompatible schema for {table}")
    image = columns["groups"].get("image_account_ids")
    if stage == "before":
        if image or PRIVACY.keys() & columns.keys():
            raise ValueError("unexpected pre-existing RC12 objects")
    elif image != "jsonb" or columns.get("privacy_key_policy", {}).get("#pk") != "key_id" or any(not set(fields.split()) <= columns.get(n, {}).keys()
                                 for n, fields in PRIVACY.items()):
        raise ValueError("RC12 schema incomplete")
    policy = columns.get("privacy_key_policy", {})
    if has_ocr:
        if policy.get("image_ocr") != "bool" or read(sql, """
            SELECT to_json(EXISTS (
                SELECT 1 FROM pg_attribute a JOIN pg_attrdef d
                    ON d.adrelid=a.attrelid AND d.adnum=a.attnum
                WHERE a.attrelid='public.privacy_key_policy'::regclass
                AND a.attname='image_ocr' AND a.attnotnull
                AND pg_get_expr(d.adbin,d.adrelid)='false'
            ))""") is not True:
            raise ValueError("invalid image_ocr schema")
    elif "image_ocr" in policy:
        raise ValueError("unexpected image_ocr column")


def scan(sql, secret, name):
    if name in EXTENSIONS:
        table, keys, payload = EXTENSIONS[name]
    else:
        table, keys = name, TABLES[name][0]
        ignore = ", ".join(f"'{col}'" for col in ["updated_at", *IGNORE.get(table, [])])
        payload = f"to_jsonb(r) - ARRAY[{ignore}]::text[]"
    mac = hmac.new(secret, name.encode() + b"\0", "sha256")
    count, cursor = 0, None
    while True:
        where = "" if cursor is None else f"WHERE ({keys}) > ({','.join(map(str, cursor))})"
        # Only the last numeric key, count and a hash of ordered fixed-size
        # row hashes leave PostgreSQL. The HMAC secret never enters SQL.
        size, last, digest = read(sql, f"""
            WITH batch AS MATERIALIZED (
                SELECT {keys}, sha256(convert_to(({payload})::text, 'UTF8')) AS fingerprint
                FROM public.{table} AS r {where} ORDER BY {keys} LIMIT {BATCH}
            )
            SELECT json_build_array(count(*),
                (SELECT json_build_array({keys}) FROM batch ORDER BY {keys.replace(',', ' DESC,')} DESC LIMIT 1),
                encode(sha256(string_agg(fingerprint, ''::bytea ORDER BY {keys})), 'hex'))
            FROM batch""")
        if size == 0 and last is None and digest is None:
            break
        if not (0 < size <= BATCH and len(last) == len(keys.split(","))
                and all(type(k) is int for k in last) and (cursor is None or last > cursor)
                and re.fullmatch("[0-9a-f]{64}", digest)):
            raise ValueError(f"invalid batch for {table}")
        mac.update(bytes.fromhex(digest))
        cursor = last
        count += size
        if size < BATCH:
            break
    return {"count": count, "digest": mac.hexdigest()}


def snapshot(sql, secret: bytes) -> dict:
    if not isinstance(secret, bytes) or len(secret) < 32:
        raise ValueError("use a random secret of at least 32 bytes")
    entries = read(sql, "SELECT json_agg(json_build_array(filename, checksum) ORDER BY filename) FROM public.schema_migrations") or []
    history = dict(entries)
    if len(history) != len(entries):
        raise ValueError("duplicate migration names")
    stage = stage_for(history)
    check_schema(sql, stage, OCR_MIGRATION in history)
    tables = {n: scan(sql, secret, n) for n in TABLES}
    result = {"stage": stage, "migrations": history, "tables": tables}
    if stage == "after":
        tables.update({n: scan(sql, secret, n) for n in EXTENSIONS})
        result["images_unconfigured"] = read(sql, """
            SELECT to_json(NOT EXISTS (
                SELECT 1 FROM public.groups WHERE image_account_ids IS NOT NULL
            ) AND EXISTS (
                SELECT 1 FROM pg_attribute WHERE attrelid='public.groups'::regclass
                AND attname='image_account_ids' AND NOT attnotnull AND NOT atthasdef
            ))""")
    return result


def verify(before, after):
    if after["stage"] != "after" or OCR_MIGRATION not in after["migrations"]:
        raise ValueError("missing RC15 migrations")
    for data in (before, after):
        if stage_for(data["migrations"]) != data["stage"]:
            raise ValueError("wrong migration stage")
        required = set(TABLES)
        if data["stage"] == "after":
            required.update(EXTENSIONS)
            if type(data.get("images_unconfigured")) is not bool:
                raise ValueError("missing image settings check")
        if data["tables"].keys() != required:
            raise ValueError("incomplete table coverage")
        for row in data["tables"].values():
            if type(row["count"]) is not int or row["count"] < 0 or not re.fullmatch("[0-9a-f]{64}", row["digest"]):
                raise ValueError("invalid snapshot")
    if not before["migrations"].items() <= after["migrations"].items():
        raise ValueError("original migration records changed")
    if before["stage"] == "before" and not after["images_unconfigured"]:
        raise ValueError("unexpected initial image account configuration")
    changed = [n for n in before["tables"] if before["tables"][n] != after["tables"][n]]
    if before["stage"] == "after" and before["images_unconfigured"] != after["images_unconfigured"]:
        raise ValueError("image account configuration changed")
    if changed:
        raise ValueError("data changed in " + ", ".join(changed))
    return True


@contextlib.contextmanager
def psql_session(prefix=(), args=()):
    """Reuse one client connection, retaining separate read-only batch transactions."""
    command = [*prefix, "psql", "-XqAtw", "-v", "ON_ERROR_STOP=1", *args]
    with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, encoding="utf8") as proc:
        def query(statement):
            marker = secrets.token_hex(24)
            proc.stdin.write(statement + "\n\\echo " + marker + "\n")
            proc.stdin.flush()
            rows = []
            for line in proc.stdout:
                if line.rstrip() == marker:
                    return "".join(rows).strip()
                rows.append(line)
            raise ValueError("database session ended during verification")
        try:
            yield query
        finally:
            proc.stdin.close()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("stage", choices=("before", "current", "after"))
    parser.add_argument("baseline", type=Path)
    args = parser.parse_args()
    if not (os.getenv("PGDATABASE") or os.getenv("PGSERVICE")):
        parser.error("set PGDATABASE or PGSERVICE explicitly")
    secret = bytes.fromhex(os.environ.pop("MIGRATION_AUDIT_SECRET", ""))
    with psql_session() as sql:
        result = snapshot(sql, secret)
    if result["stage"] != ("after" if args.stage == "current" else args.stage):
        raise ValueError("unexpected database stage")
    if args.stage != "after":
        with os.fdopen(os.open(args.baseline, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w") as out:
            json.dump(result, out, sort_keys=True)
    else:
        verify(json.loads(args.baseline.read_text(encoding="utf8")), result)
    print(json.dumps({"stage": args.stage, "counts": {n: t["count"] for n, t in result["tables"].items()}}))


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, KeyError, TypeError, AttributeError) as error:
        if str(error).startswith("data changed in "):
            sys.exit(str(error))
        sys.exit("Migration audit failed. Check connection, secret, migration history, schema and data.")
