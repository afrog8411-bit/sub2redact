import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

if __package__:
    from . import sync
else:
    import sync


class SyncTests(unittest.TestCase):
    def test_bad_version(self):
        for name in ("latest","v1.2.3-rc1","v1.2","v1.0.0^{}","v01.2.3"):
            with self.assertRaises(ValueError):
                sync.version(name)
        self.assertGreater(sync.version("v0.1.100"),sync.version("v0.1.99"))

    def test_paths(self):
        for path in ("../escape","a/../x",".git/HEAD","/abs","a/.GIT/config","a:b","x\\y","con.txt","a/","x."):
            self.assertFalse(sync.safe_path(path), path)

    def test_release_integrity(self):
        pin={"tag":"v1.0.0","commit":"a"*40}
        with patch.object(sync.urllib.request,"urlopen") as get, patch.object(sync,"git") as cmd:
            get.return_value.__enter__.return_value.read.return_value=json.dumps(
                dict(tag_name='v1.0.1',draft=False,prerelease=False)).encode()
            cmd.return_value=(f"{'d'*40} refs/heads/main\n{'b'*40} refs/tags/v1.0.0\n"
                              f"{'a'*40} refs/tags/v1.0.0^{{}}\n{'c'*40} refs/tags/v1.0.1\n").encode()
            self.assertEqual(sync.discover("magpie",pin)[0]["commit"],"c"*40)
            with self.assertRaisesRegex(ValueError,"moved"):
                sync.discover("magpie",dict(pin,commit="e"*40))
            with self.assertRaisesRegex(ValueError,"downgrade"):
                sync.discover("magpie",dict(pin,tag="v1.0.2"))

    def test_private_index_preserves_local_and_modes(self):
        with tempfile.TemporaryDirectory() as tmp:
            d=Path(tmp).resolve()
            repo=d/"repository"
            repo.mkdir()
            git=lambda *args,**kw:sync.git(repo,*args,**kw)
            git("init","-q")
            for name in ("base","remove","entry"):
                (repo/name).write_bytes(b"original")
            git("add","--all")
            git("update-index","--chmod=+x","entry")
            git("-c","user.name=Fixture","-c","user.email=fixture@example.invalid","commit","-qm","fixture")
            (repo/"base").write_bytes(b"private edit")
            git("add","base")
            old=git("write-tree")
            tree=d/"candidate"
            modes={name:v[0] for name,v in sync.export(repo,"HEAD",tree).items()}
            self.assertEqual((tree/"base").read_bytes(),b"original")
            (tree/"entry").write_bytes(b"new")
            (tree/"add").write_bytes(b"new")
            (tree/"remove").unlink()
            oid=sync.stage(repo,tree,"HEAD",d/"index",["entry","add","remove"],modes)
            self.assertEqual(git("show",oid+":add"),b"new")
            self.assertIn(b"100755",git("ls-tree",oid,"entry"))
            self.assertFalse(git("ls-tree",oid,"remove"))
            self.assertEqual(old,git("write-tree"))
            self.assertEqual((repo/"base").read_bytes(),b"private edit")

    def test_candidate_ref_is_review_only_and_repeatable(self):
        if __package__:
            from . import regression
        else:
            import regression
        with tempfile.TemporaryDirectory() as tmp:
            d=Path(tmp).resolve()
            repo=d/"repo"
            upstream=d/"official"
            for where in (repo,upstream):
                where.mkdir()
                sync.git(where,"init","-q")
                sync.git(where,"config","user.name","Fixture")
                sync.git(where,"config","user.email","fixture@example.invalid")
            def commit(src, value):
                (src/"test.go").write_bytes(value)
                sync.git(src,"add","--all")
                sync.git(src,"commit","-qm","fixture")
                return sync.git(src,"rev-parse","HEAD").decode().strip()
            v1=commit(upstream,b"old")
            v2=commit(upstream,b"new")
            pins={"sub2api":{"tag":"v1.0.0","commit":v1}}
            latest={"sub2api":{"tag":"v1.0.1","commit":v2}}
            (repo/sync.LOCK).parent.mkdir(parents=True)
            (repo/sync.LOCK).write_bytes(sync.encode(pins))
            base=commit(repo,b"old")
            (repo/"test.go").write_bytes(b"local edits")
            with patch.object(sync,"ROOT",repo), patch.object(sync,"fetch",return_value=upstream), patch.object(regression,"run") as run:
                run.return_value={"passed":False}
                self.assertEqual(sync.build(d,base,pins,latest,{"sub2api":{}}),"failed")
                self.assertEqual(sync.git(repo,"branch","--list","sync/*"),b"")
                run.return_value={"passed":True}
                for _ in range(2):
                    report={"sub2api":{}}
                    self.assertEqual(sync.build(d,base,pins,latest,report),"candidate")
                    self.assertEqual(sync.git(repo,"show",report["branch"]+":test.go"),b"new")
                    self.assertEqual(sync.git(repo,"rev-parse","HEAD").decode().strip(),base)
                    self.assertEqual((repo/"test.go").read_bytes(),b"local edits")
