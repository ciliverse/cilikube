import base64, glob, hashlib, json, os, sys, tarfile, time
manifest=json.loads(base64.b64decode(os.environ["BUNDLE_SPEC"]))
manifest.update(os=os.environ["ID"], os_version=os.environ["VERSION_ID"], arch=os.environ["arch"])
with open("refs") as refs:
    manifest["images"]=refs.read().splitlines()
files=["images.tar"]+sorted(glob.glob("packages/*.deb")+glob.glob("packages/*.rpm"))
manifest["files"]={}
total = sum(os.path.getsize(path) for path in files)
manifest["payload_bytes"] = total
done, last = 0, 0
for path in files:
    digest=hashlib.sha256()
    with open(path,"rb") as f:
        for chunk in iter(lambda: f.read(1024*1024), b""):
            digest.update(chunk)
            done += len(chunk)
            now = time.monotonic()
            if now - last >= 1 or done == total:
                print(f"CILIKUBE_PROGRESS\tchecksum\t{done}\t{total}\t{path}", file=sys.stderr, flush=True)
                last = now
    manifest["files"][path]=digest.hexdigest()
with open("manifest.json","w") as f:
    json.dump(manifest,f,separators=(",",":"))
# Only literal ranges travel over SSH. The receiver validates all reconstructed
# members and writes an ordinary, self-contained tar, including on a full hit.
with open("cached-digests") as f:
    cached = set(f.read().split())

def matches(path):
    if manifest["files"][path] in cached:
        return [(0, os.path.getsize(path), manifest["files"][path])]
    spans = []
    if path == "images.tar" and cached:
        with tarfile.open(path, "r:") as images:
            for member in images:
                name = member.name[2:] if member.name.startswith("./") else member.name
                prefix = "blobs/sha256/"
                if name.startswith(prefix) and name[len(prefix):] in cached and member.isreg() and member.size >= 65536:
                    spans.append((member.offset_data, member.size, name[len(prefix):]))
                    if len(spans) == 4096:
                        break
    return spans

class LiteralRanges:
    def __init__(self, source, spans):
        self.source = source
        self.spans = iter(spans)
        self.next = next(self.spans, None)

    def read(self, size):
        pieces = []
        while size:
            pos = self.source.tell()
            if self.next and pos == self.next[0]:
                self.source.seek(self.next[1], os.SEEK_CUR)
                self.next = next(self.spans, None)
                continue
            count = min(size, self.next[0] - pos) if self.next else size
            piece = self.source.read(count)
            if not piece:
                break
            pieces.append(piece)
            size -= len(piece)
        return b"".join(pieces)

reuse = {path: matches(path) for path in files}
saved = sum(length for spans in reuse.values() for _, length, _ in spans)
with os.fdopen(7,"wb") as output, tarfile.open(fileobj=output,mode="w|",bufsize=256*1024) as archive:
    archive.copybufsize = 256*1024
    for path in ["manifest.json"] + files:
        info = archive.gettarinfo(path, arcname=path)
        spans = reuse.get(path, [])
        if path == "manifest.json" and saved:
            info.pax_headers["CILIKUBE.reused"] = str(saved)
        if spans:
            info.pax_headers["CILIKUBE.copy"] = json.dumps([{"at": at, "hash": digest} for at, _, digest in spans],separators=(",",":"))
            info.size -= sum(length for _, length, _ in spans)
        with open(path, "rb") as source:
            archive.addfile(info, LiteralRanges(source, spans) if spans else source)
