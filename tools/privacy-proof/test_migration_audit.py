"""Synthetic query results only. No database, network or production credentials."""
import copy
import json
import re
import unittest
from unittest.mock import patch

import migration_audit as audit


SECRET = bytes(range(32))


class FakeSQL:
    def __init__(self, stage):
        self.history = [[n, sorted(hashes)[0]] for n, hashes in audit.approved().items()
                        if n not in audit.ADDITIONS or stage == "after"]
        self.schema = {}
        for table, (keys, fields) in audit.TABLES.items():
            self.schema[table] = dict.fromkeys(keys.split(",") + fields.split(), "int8")
            self.schema[table]["#pk"] = keys
        if stage == "after":
            self.schema["groups"]["image_account_ids"] = "jsonb"
            for n, cols in audit.PRIVACY.items():
                self.schema[n] = dict.fromkeys(cols.split(), "int8")
            self.schema["privacy_key_policy"]["#pk"] = "key_id"
            self.schema["privacy_key_policy"]["image_ocr"] = "bool"
        self.queries = []
        self.valid_ocr = True
        self.changed = None

    def __call__(self, query):
        self.queries.append(query)
        if "public.schema_migrations" in query:
            return json.dumps(self.history)
        if "schema_columns" in query:
            return json.dumps(self.schema)
        if "JOIN pg_attrdef" in query:
            return json.dumps(self.valid_ocr)
        if "SELECT to_json(NOT EXISTS" in query:
            return "true"
        name = re.search(r"FROM public\.(\w+) AS r", query)[1]
        if "WHERE (" in query:
            return "[0,null,null]"
        if "jsonb_build_array(id, image_account_ids" in query:
            name = "groups.image_account_ids"
        keys = audit.EXTENSIONS[name][1].split(",") if name in audit.EXTENSIONS else audit.TABLES[name][0].split(",")
        return json.dumps([1, [7] * len(keys), ("f" if name == self.changed else "a") * 64])


class AuditTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.before = audit.snapshot(FakeSQL("before"), SECRET)
        cls.after = audit.snapshot(FakeSQL("after"), SECRET)

    def test_stages(self):
        self.assertTrue(audit.verify(self.before, self.after))
        self.assertTrue(audit.verify(self.after, self.after))
        with self.assertRaises(ValueError):
            audit.verify(self.before, self.before)
        self.assertEqual(len(self.before["migrations"]), 306)
        self.assertEqual(sum(k.startswith("253_") for k in self.after["migrations"]), 2)

    def test_rc12_upgrade(self):
        sql = FakeSQL("after")
        sql.history = [row for row in sql.history if row[0] not in (audit.MEDIA_MIGRATION, audit.OCR_MIGRATION)]
        del sql.schema["privacy_key_policy"]["image_ocr"]
        baseline = audit.snapshot(sql, SECRET)
        self.assertEqual(len(baseline["migrations"]), 310)
        self.assertEqual(len(self.after["migrations"]), 312)
        self.assertTrue(audit.verify(baseline, self.after))
        with self.assertRaisesRegex(ValueError, "missing RC15"):
            audit.verify(baseline, baseline)

    def test_rc13_upgrade_and_ocr_schema(self):
        sql = FakeSQL("after")
        sql.history = [row for row in sql.history if row[0] != audit.OCR_MIGRATION]
        with self.assertRaisesRegex(ValueError, "unexpected image_ocr"):
            audit.snapshot(sql, SECRET)
        del sql.schema["privacy_key_policy"]["image_ocr"]
        baseline = audit.snapshot(sql, SECRET)
        self.assertEqual(len(baseline["migrations"]), 311)
        self.assertTrue(audit.verify(baseline, self.after))
        sql = FakeSQL("after")
        sql.valid_ocr = False
        with self.assertRaisesRegex(ValueError, "image_ocr"):
            audit.snapshot(sql, SECRET)
        sql = FakeSQL("after")
        sql.history = [row for row in sql.history if row[0] != audit.MEDIA_MIGRATION]
        with self.assertRaisesRegex(ValueError, "partial"):
            audit.snapshot(sql, SECRET)

    def test_migration_errors(self):
        for change in ("partial", "new", "tamper", "duplicate"):
            sql = FakeSQL("after")
            if change == "partial":
                sql.history.remove(next(row for row in sql.history if row[0].startswith("253_")))
            elif change == "new":
                sql.history.append(["256_unknown.sql", "1" * 64])
            elif change == "tamper":
                sql.history[0][1] = "0" * 64
            else:
                sql.history.append(sql.history[0])
            with self.subTest(change=change), self.assertRaises(ValueError):
                audit.snapshot(sql, SECRET)

    def test_accepted_legacy_checksum_cannot_be_rewritten(self):
        changed = copy.deepcopy(self.after)
        name = "054_drop_legacy_cache_columns.sql"
        changed["migrations"][name] = sorted(audit.approved()[name])[1]
        self.assertEqual(audit.stage_for(changed["migrations"]), "after")
        with self.assertRaisesRegex(ValueError, "records changed"):
            audit.verify(self.before, changed)

    def test_missing_schema(self):
        for table, field in (("account_groups", "#pk"), ("users", "password_hash"), ("privacy_key_policy", "version"),
                             ("privacy_key_policy", "image_ocr"),
                             ("groups", "image_account_ids"), ("api_keys", "quota_used")):
            sql = FakeSQL("after")
            del sql.schema[table][field]
            with self.assertRaises(ValueError):
                audit.snapshot(sql, SECRET)

    def test_batching_and_privacy(self):
        sql = FakeSQL("before")
        with patch.object(audit, "BATCH", 1):
            baseline = audit.snapshot(sql, SECRET)
        self.assertEqual(baseline, self.before)
        queries = " ".join(sql.queries)
        self.assertTrue(all(q.startswith("BEGIN READ ONLY;") for q in sql.queries))
        self.assertIn("WHERE (account_id,group_id) > (7,7)", queries)
        self.assertIn("ORDER BY account_id DESC,group_id DESC", queries)
        self.assertIn("last_login_at", queries)
        self.assertNotIn(SECRET.hex(), queries + json.dumps(baseline))
        self.assertNotIn("a" * 64, json.dumps(baseline))
        with self.assertRaises(ValueError):
            audit.snapshot(sql, b"short")
        with self.assertRaisesRegex(ValueError, "data changed"):
            audit.verify(baseline, audit.snapshot(FakeSQL("after"), bytes(32)))

    def test_detect_changes(self):
        for name in audit.TABLES:
            sql = FakeSQL("after")
            sql.changed = name
            with self.subTest(table=name), self.assertRaisesRegex(ValueError, name):
                audit.verify(self.before, audit.snapshot(sql, SECRET))
        incomplete = copy.deepcopy(self.after)
        del incomplete["tables"]["groups"]
        with self.assertRaises(ValueError):
            audit.verify(self.before, incomplete)

    def test_privacy_persistence(self):
        for name in audit.EXTENSIONS:
            sql = FakeSQL("after")
            sql.changed = name
            with self.subTest(table=name), self.assertRaisesRegex(ValueError, name):
                audit.verify(self.after, audit.snapshot(sql, SECRET))
            self.assertFalse(any("FROM public.privacy_daily_stats" in q for q in sql.queries))
        configured = copy.deepcopy(self.after)
        configured["images_unconfigured"] = False
        with self.assertRaisesRegex(ValueError, "initial image"):
            audit.verify(self.before, configured)
        self.assertTrue(audit.verify(configured, configured))

    def test_sql_error_redacted(self):
        def broken(_):
            raise RuntimeError("private-value")
        with self.assertRaises(ValueError) as result:
            audit.snapshot(broken, SECRET)
        self.assertNotIn("private-value", str(result.exception))


if __name__ == "__main__":
    unittest.main()
