"""Check official releases and build disposable, review-only Git candidates."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import urllib.request

if __package__:
    from . import sub2, vendor
else:
    import sub2, vendor

ROOT = Path(__file__).resolve().parents[2]
LOCK = Path("tools/upstream/lock.json")
REPOS = {"sub2api": "Wei-Shaw/sub2api", "magpie": "yetone/magpie"}
SHA = re.compile(r"[0-9a-f]{40}")
TAG = re.compile(r"v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)", re.ASCII)


def git(where, *args, data=None, env=None, check=True):
    result = subprocess.run(["git", "-C", str(where), *args], input=data,
                            capture_output=True, timeout=300, check=False,
                            env={**os.environ, "GIT_TERMINAL_PROMPT":"0", **(env or {})})
    if result.returncode:
        if not check:
            return b""
        raise RuntimeError(f"git {args[0]} failed ({result.returncode}): " +
                           result.stderr.decode(errors="replace")[-500:])
    return result.stdout


def version(tag):
    match = TAG.fullmatch(tag)
    if not match:
        raise ValueError("Expected stable vX.Y.Z release")
    return tuple(map(int, match.groups()))


def validate(pins):
    if set(pins) != REPOS.keys():
        raise ValueError("Both upstream pins required")
    for pin in pins.values():
        version(pin["tag"])
        if not SHA.fullmatch(pin["commit"]):
            raise ValueError("Expected full upstream commit SHA")
    return pins


def discover(name, pin):
    repo = REPOS[name]
    req = urllib.request.Request("https://api.github.com/repos/"+repo+"/releases/latest",
                                 headers={"Accept":"application/vnd.github+json",
                                          "User-Agent":"Sub2Redact-sync"})
    with urllib.request.urlopen(req, timeout=30) as response:
        release = json.loads(response.read(4 << 20))
    tag = release["tag_name"]
    if release["draft"] or release["prerelease"] or version(tag) < version(pin["tag"]):
        raise ValueError(f"{name}: unexpected release or downgrade")
    refs = ["refs/tags/"+v for v in sorted({tag,pin["tag"]})]
    raw = git(ROOT, "ls-remote", "https://github.com/"+repo+".git",
              "refs/heads/main", *refs, *(r+"^{}" for r in refs))
    found = {ref:sha for sha,ref in (line.split() for line in raw.decode().splitlines())}
    def resolve(t):
        ref = "refs/tags/"+t
        return found.get(ref+"^{}",found[ref])
    if resolve(pin["tag"]) != pin["commit"]:
        raise ValueError(f"{name}: pinned tag moved")
    head = found["refs/heads/main"]
    if not SHA.fullmatch(head) or not SHA.fullmatch(resolve(tag)):
        raise ValueError("Missing verified tag or head")
    return {"tag":tag,"commit":resolve(tag)}, head


def fetch(cache, name, pin):
    repo = cache/(name+".git")
    repo.mkdir(parents=True, exist_ok=True)
    if not (repo/"HEAD").exists():
        git(repo, "init", "--bare", "-q")
    sha = pin["commit"]
    if not git(repo,"rev-parse","--verify",sha+"^{commit}",check=False):
        git(repo,"fetch","--no-tags","--depth=1","https://github.com/"+REPOS[name]+".git",
            "refs/tags/"+pin["tag"])
        got = git(repo,"rev-parse","FETCH_HEAD^{commit}").decode().strip()
        if got != sha:
            raise ValueError(f"{name}: fetched unexpected commit")
    git(repo,"update-ref","refs/verified/"+sha,sha)
    return repo


def safe_path(path):
    return all(p and p not in (".","..") and p.casefold()!=".git"
               and not p.endswith((" ", ".")) and not re.match(r"^(con|prn|aux|nul|conin\$|conout\$|(?:com|lpt)[0-9¹²³]) *(?:\.|$)|^[^.]{1,6}~\d+(?:\.|$)",p,re.I)
               and not re.search(r'[<>:"\\|?*\x00-\x1f]',p) for p in path.split("/"))


def export(repo, sha, dest, selected=None):
    """Materialize Git blobs directly. No symlinks, smudge filters or export substitutions."""
    entries, seen = {}, {}
    for record in git(repo,"ls-tree","-rz",sha).split(b"\0"):
        if not record:
            continue
        meta, name = record.split(b"\t",1)
        mode,kind,oid = meta.decode().split()
        name = name.decode()
        if not safe_path(name) or mode not in ("100644","100755") or kind!="blob":
            raise ValueError(f"Unsupported archive path: {name!r}")
        if seen.setdefault(name.casefold(),name)!=name:
            raise ValueError("Case collision: "+name)
        entries[name]=(mode,oid)
    inventory=entries
    if selected is not None:
        entries={k:v for k,v in inventory.items() if k in selected}
    dest.mkdir()
    with tempfile.TemporaryFile() as pack:
        subprocess.run(["git","-C",str(repo),"cat-file","--batch"],
                       input=b"".join(oid.encode()+b"\n" for _,oid in entries.values()),
                       stdout=pack,check=True,timeout=180)
        pack.seek(0)
        for name,(mode,oid) in entries.items():
            header=pack.readline().split()
            if header[:2]!=[oid.encode(),b"blob"] or int(header[2])>256<<20:
                raise ValueError("Unsupported blob: "+name)
            size=int(header[2])
            contents=pack.read(size)
            if len(contents)!=size or pack.read(1)!=b"\n":
                raise ValueError("Incomplete source archive")
            path=dest/name
            path.parent.mkdir(exist_ok=True,parents=True)
            with path.open("xb") as f:
                f.write(contents)
            if mode=="100755":
                path.chmod(0o755)
    return inventory


def stage(repo, tree, parent, index, changes, modes):
    """Update only a private index. Do not run upstream git attributes/filters."""
    env={"GIT_INDEX_FILE":str(index)}
    git(repo,"read-tree",parent,env=env)
    updates=bytearray()
    for name in sorted(set(changes)):
        if not safe_path(name):
            raise ValueError("Invalid candidate path")
        path=tree/name
        mode,oid="0","0"*40
        if path.exists():
            if not path.is_file() or path.resolve()!=path:
                raise ValueError("Unsafe candidate file")
            mode=modes.get(name,"100644")
            oid=git(repo,"hash-object","-w","--stdin",data=path.read_bytes()).decode().strip()
        updates.extend(f"{mode} {oid}\t{name}\0".encode())
    git(repo,"update-index","-z","--index-info",data=bytes(updates),env=env)
    return git(repo,"write-tree",env=env).decode().strip()


def save(path, data):
    path.parent.mkdir(parents=True,exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=path.parent,delete=False) as f:
        f.write(data)
    os.replace(f.name,path)


def encode(obj):
    return (json.dumps(obj,ensure_ascii=False,indent=2)+"\n").encode()


def build(cache, parent, pins, latest, report, run_tests=True):
    if pins==latest:
        return "current"
    with tempfile.TemporaryDirectory(prefix="s2-sync-") as folder:
        temp=Path(folder).resolve()
        tree=temp/"candidate"
        modes={n:m for n,(m,_) in export(ROOT,parent,tree).items()}
        paths=[LOCK.as_posix()]
        review=[]
        for name,old in pins.items():
            new=latest[name]
            if name=="sub2api" and new==old:
                continue
            before=temp/(name+"-old")
            upstream=fetch(cache,name,old)
            selection=None
            if name=="magpie":
                selection=set(json.loads((tree/vendor.META/"manifest.json").read_bytes())["files"])
            prev=export(upstream,old["commit"],before,selection)
            if new==old:
                report[name]["verify"]=vendor.verify(tree,before)
                continue
            after=temp/(name+"-new")
            updated=export(fetch(cache,name,new),new["commit"],after,selection)
            delta=sorted(k for k in prev.keys()|updated.keys() if prev.get(k)!=updated.get(k))
            report[name]["upstream_paths"]=delta
            if name=="sub2api":
                info=sub2.update(tree,before,after)
                for key in ("added","modified","deleted","merged"):
                    paths.extend(info[key])
                for k in info["added"]:
                    modes[k]=updated[k][0]
                info["mode_changes"]=[k for k in delta if k in prev and k in updated and prev[k][0]!=updated[k][0]]
                if info["protected"] or info["migration_collisions"] or info["mode_changes"]:
                    review.append("sub2api: protected files, migrations or mode changes")
            else:
                info=vendor.update(tree,before,after,added=sorted(updated.keys()-prev.keys()))
                paths.extend((vendor.TARGET/k).as_posix() for k in info["changed"])
                paths.extend((vendor.META/k).as_posix() for k in ("manifest.json","compat.patch"))
                if info["review_required"]:
                    review.append("magpie: review file selection and notices")
            report[name]["delta"]=info
        (tree/LOCK).write_bytes(encode(latest))
        result=stage(ROOT,tree,parent,temp/"index",paths,modes)
        report["tree"]=result
        report["review"]=review
        directory=cache/"reports"/result
        save(directory/"candidate.patch",git(ROOT,"diff","--binary","--no-ext-diff","--no-textconv",parent,result))
        report["patch"]=str(directory/"candidate.patch")
        if review:
            # A partial patch (e.g. a new dependency not selected yet) is
            # not a complete candidate. Review before running any of it.
            return "review"
        if not run_tests:
            return "untested"
        if __package__:
            from . import regression
        else:
            import regression
        # A Magpie release outside the selected package set only advances
        # provenance. Prove this from the candidate Git tree, not timestamps.
        changed=git(ROOT,"diff","--name-only","-z",parent,result).split(b"\0")
        if [path for path in changed if path]==[LOCK.as_posix().encode()]:
            report["tests"]={"passed":True,"scope":"pin only: byte-identical source tree and vendor replay"}
        else:
            report["tests"]=regression.run(tree)
        if not report["tests"]["passed"]:
            return "failed"
        if any(path.startswith("frontend/") for path in paths) and not report["tests"].get("frontend_passed"):
            review.append("frontend changes require panel checks")
        if review:
            return "review"
        ref="refs/heads/sync/dual-"+result[:16]
        existing=git(ROOT,"rev-parse","--verify",ref,check=False).decode().strip()
        if existing:
            if git(ROOT,"rev-parse",ref+"^{tree}").decode().strip()!=result:
                raise RuntimeError("Existing candidate changed; refusing to overwrite")
        else:
            title="Review "+", ".join(n+" "+v["tag"] for n,v in latest.items() if v!=pins[n])
            commit=git(ROOT,"commit-tree",result,"-p",parent,"-m",title).decode().strip()
            git(ROOT,"update-ref",ref,commit,"0"*40)
        report["branch"]=ref.removeprefix("refs/heads/")
        return "candidate"


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command",choices=("verify","check","prepare"))
    parser.add_argument("--base",default="HEAD")
    parser.add_argument("--no-tests",action="store_true",help="write a patch only; never publish a candidate ref")
    parser.add_argument("--cache",type=Path)
    args=parser.parse_args()
    parent=git(ROOT,"rev-parse","--verify","--end-of-options",args.base+"^{commit}").decode().strip()
    gitdir=Path(git(ROOT,"rev-parse","--absolute-git-dir").decode().strip())
    cache=(args.cache or gitdir/"upstream-sync").resolve()
    cache.mkdir(parents=True,exist_ok=True)
    report={"base":parent,"status":"error"}
    try:
        pins=validate(json.loads(git(ROOT,"show",parent+":"+LOCK.as_posix())))
        if args.command=="verify":
            with tempfile.TemporaryDirectory() as folder:
                path=Path(folder)/"magpie"
                pin=pins["magpie"]
                selection=set(json.loads((ROOT/vendor.META/"manifest.json").read_bytes())["files"])
                export(fetch(cache,"magpie",pin),pin["commit"],path,selection)
                report["verify"]=vendor.verify(ROOT,path)
                fetch(cache,"sub2api",pins["sub2api"])
            report["status"]="verified"
            print(encode(report).decode())
            return 0
        latest={}
        for name,pin in pins.items():
            latest[name],head=discover(name,pin)
            report[name]={"pinned":pin,"release":latest[name],"main":head}
        validate(latest)
        if args.command=="check":
            report["status"]="current" if pins==latest else "available"
        else:
            report["status"]=build(cache,parent,pins,latest,report,not args.no_tests)
    except Exception as exc:
        report["error"]=str(exc)[:1500]
    target=cache/(args.command+".json")
    if target.exists():
        last=json.loads(target.read_bytes())
        report["main_changed"]=[n for n in REPOS if n in report and last.get(n,{}).get("main")!=report[n]["main"]]
    save(target,encode(report))
    print("Status:",report["status"],"Report:",target)
    for name in REPOS:
        if name in report:
            print(name,report[name]["pinned"]["tag"],"->",report[name]["release"]["tag"])
    if "error" in report:
        print(report["error"])
    return 0 if report["status"] in ("current","available","candidate") else 1


if __name__=="__main__":
    raise SystemExit(main())
