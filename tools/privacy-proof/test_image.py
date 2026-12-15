import hashlib
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest
import zipfile

from verify_image import verify_image


class CheckImage(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        self.exe, self.oci, self.src, self.proof = (self.root/name for name in ('program','oci.tar','src.zip','proof'))
        self.revision = 'f'*40
        self.exe.write_bytes(b'test fixture')
        with zipfile.ZipFile(self.src,'w') as files:
            files.writestr('test','unit')
            files.comment = self.revision.encode()

    @staticmethod
    def put(archive,name,content):
        entry = tarfile.TarInfo(name)
        entry.size=len(content)
        archive.addfile(entry,io.BytesIO(content))

    def fixture(self,binary=b'test fixture',revision=None,extra_layer=False,tamper=False):
        blobs={}
        def blob(item):
            raw=item if isinstance(item,bytes) else json.dumps(item).encode()
            sha=hashlib.sha256(raw).hexdigest()
            blobs[sha]=raw
            return dict(digest='sha256:'+sha,size=len(raw))
        def layer(filename,value):
            stream=io.BytesIO()
            with tarfile.open(fileobj=stream,mode='w:gz') as layer_tar:
                self.put(layer_tar,filename,value)
            return blob(stream.getvalue())
        layers=[layer('app/sub2api',binary)]
        if extra_layer:
            layers.append(layer('app/.wh.sub2api',b''))
        labels={'org.opencontainers.image.revision':revision or self.revision,
                'org.opencontainers.image.title':'Sub2Redact'}
        config=blob(dict(os='linux',architecture='amd64',config=dict(Labels=labels,
                   Entrypoint=['/app/docker-entrypoint.sh'],Cmd=['/app/sub2api'])))
        manifest=blob(dict(config=config,layers=layers))
        top=blob(dict(manifests=[manifest]))
        if tamper:
            blobs[config['digest'][7:]]+=b' '
        with tarfile.open(self.oci,mode='w') as archive:
            self.put(archive,'index.json',json.dumps(dict(manifests=[top])).encode())
            for name,value in blobs.items():
                self.put(archive,'blobs/sha256/'+name,value)
        self.proof.write_text(json.dumps(dict(executable_sha256=hashlib.sha256(self.exe.read_bytes()).hexdigest(),
                                 container_image=top['digest'],release_image=True,
                                 build=dict(commit=self.revision,binary_checked=True))))
        return verify_image(self.exe,self.oci,self.src,self.proof)

    def test_matching(self):
        self.assertEqual(self.fixture()['commit'],self.revision)

    def test_inconsistent_image(self):
        for updates in [dict(revision='a'*40),dict(binary=b'other binary'),dict(tamper=True),dict(extra_layer=True)]:
            with self.subTest(updates=updates),self.assertRaises(ValueError):
                self.fixture(**updates)
