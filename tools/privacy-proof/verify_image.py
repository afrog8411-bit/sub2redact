"""Offline docker-save / OCI consistency check. Does not load or execute the image."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import tarfile
import zipfile

from verify_release import digest, pairs, require


def verify_image(binary, image, source, receipt):
    proof = json.loads(receipt.read_bytes(),object_pairs_hook=pairs)
    expected = digest(binary)
    commit = proof['build']['commit']
    iid = proof['container_image']
    require(re.fullmatch('[a-f0-9]{40}',commit) and re.fullmatch('sha256:[a-f0-9]{64}',iid)
            and proof['release_image'] is True and proof['build']['binary_checked'] is True
            and proof['executable_sha256'] == expected,'different runtime build')
    with zipfile.ZipFile(source) as src:
        require(src.comment == commit.encode('ascii') and src.testzip() is None,'source archive')
    with tarfile.open(image,'r:') as archive:
        by_name = {}
        for entry in archive:
            if entry.isdir():
                continue
            require(entry.isfile() and entry.name not in by_name,'non-regular or duplicate member')
            by_name[entry.name] = entry
            if entry.name.startswith('blobs/'):
                require(re.fullmatch('blobs/sha256/[0-9a-f]{64}',entry.name),'unknown blob format')
                with archive.extractfile(entry) as f:
                    require(hashlib.file_digest(f,'sha256').hexdigest() == entry.name.split('/')[-1],
                            'blob digest')

        def read_json(name):
            obj = by_name[name]
            require(0<obj.size<=16<<20,'invalid metadata size')
            with archive.extractfile(obj) as f:
                return json.loads(f.read(),object_pairs_hook=pairs)

        def blob_path(ref):
            require(re.fullmatch(r'sha256:[0-9a-f]{64}',ref['digest']), 'invalid descriptor')
            name = 'blobs/sha256/'+ref['digest'][7:]
            require(type(ref['size']) is int and by_name[name].size == ref['size'],'descriptor size')
            return name

        def manifests(document,depth=0):
            require(depth<=3,'excessive manifest nesting')
            for ref in document['manifests']:
                child = read_json(blob_path(ref))
                if 'manifests' in child:
                    yield from manifests(child,depth+1)
                elif 'config' in child and 'layers' in child:
                    yield ref['digest'],child

        index = read_json('index.json')
        selected = []
        for mid,manifest in manifests(index):
            cfg = read_json(blob_path(manifest['config']))
            if cfg.get('os') == 'linux' and cfg.get('architecture') == 'amd64':
                selected.append((mid,manifest,cfg))
        require(len(selected)==1, 'expected one Linux amd64 image')
        mid,manifest,cfg = selected[0]
        require(len(index['manifests'])==1 and
                iid in (index['manifests'][0]['digest'],mid,manifest['config']['digest']),'image identifier')
        if 'manifest.json' in by_name:
            # docker load can also read this compatibility manifest.
            legacy=read_json('manifest.json')
            require(len(legacy)==1 and legacy[0]['Config']==blob_path(manifest['config']) and
                    legacy[0]['Layers']==[blob_path(item) for item in manifest['layers']],
                    'mismatched compatibility manifest')
        settings = cfg['config']
        labels = settings['Labels']
        require(labels['org.opencontainers.image.revision']==commit and
                labels['org.opencontainers.image.title']=='Sub2Redact' and
                settings['Entrypoint']==['/app/docker-entrypoint.sh'] and
                settings['Cmd']==['/app/sub2api'],'image metadata')
        # Read only regular file content. No paths from the archive are extracted.
        actual = None
        for ref in manifest['layers']:
            with archive.extractfile(blob_path(ref)) as data, tarfile.open(fileobj=data,mode='r|*') as layer:
                for entry in layer:
                    name = entry.name.removeprefix('./')
                    if name in ('.wh.app','app/.wh..wh..opq','app/.wh.sub2api'):
                        actual = None
                    elif name == 'app/sub2api':
                        require(entry.isfile() and entry.size==binary.stat().st_size,'image executable type or size')
                        with layer.extractfile(entry) as f:
                            h = hashlib.sha256()
                            while chunk := f.read(1<<20):
                                h.update(chunk)
                            actual=h.hexdigest()
        require(actual==expected,'image binary digest')
        return dict(commit=commit, image=iid, executable_sha256=actual)


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    for field in ('binary','image','source','receipt'):
        parser.add_argument(field,type=Path)
    try:
        print(json.dumps(verify_image(**vars(parser.parse_args()))))
    except (OSError,ValueError,KeyError,TypeError,tarfile.TarError,zipfile.BadZipFile) as e:
        raise SystemExit('Image consistency check failed: '+type(e).__name__) from None
