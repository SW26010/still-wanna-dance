"""Download and verify a frozen evidence archive; Python standard library only."""
import argparse
import hashlib
import io
import json
import re
import stat
import urllib.error
import urllib.parse
import urllib.request
import zipfile
from pathlib import Path, PurePosixPath

ROOT = Path(__file__).resolve().parents[1]
GITHUB_API = 'https://api.github.com'
REPOSITORY_NAME = re.compile(r'[A-Za-z0-9-]+/(?!\.{1,2}$)[A-Za-z0-9_.-]+')

class RepositoryRedirect(urllib.request.HTTPRedirectHandler):
    # urllib counts distinct targets, so also stop on a repeated target.
    max_redirections = 3
    max_repeats = 1
    # These are always GETs. Python 3.10 lacks a handler for 308.
    http_error_308 = urllib.request.HTTPRedirectHandler.http_error_307

    def __init__(self, id_path):
        self.id_path = id_path

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        target = urllib.parse.urlsplit(newurl)
        named = target.path.startswith('/repos/') and REPOSITORY_NAME.fullmatch(target.path.removeprefix('/repos/'))
        if (target.scheme != 'https' or target.netloc != 'api.github.com' or target.fragment
                or (target.path != self.id_path and not named)):
            raise urllib.error.HTTPError(req.full_url, code, 'Unexpected repository redirect', headers, fp)
        return urllib.request.Request(GITHUB_API + target.path)

def current_repository(repo_id, recorded_name):
    id_path = f'/repositories/{repo_id}'
    opener = urllib.request.build_opener(RepositoryRedirect(id_path))
    for path in (id_path, f'/repos/{recorded_name}'):
        try:
            with opener.open(GITHUB_API + path, timeout=30) as response:
                project = json.load(response)
            break
        except urllib.error.HTTPError as error:
            error.close()
            if path != id_path or error.code not in (404, 410):
                raise
    name = project.get('full_name', '')
    if str(project.get('id')) != repo_id or not REPOSITORY_NAME.fullmatch(name):
        raise ValueError('Repository identity mismatch')
    return name

def archive_url(record, default_tag, names, current):
    # Keep the recorded URL as evidence, but never download from an old owner.
    tag, name = record.get('releaseTag', default_tag), record['name']
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]*', tag) or not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]*\.zip', name):
        raise ValueError('Invalid archive tag or name')
    suffix = f'/releases/download/{tag}/{name}'
    if record['url'] not in {f'https://github.com/{repo}{suffix}' for repo in [*names, current]}:
        raise ValueError('Unexpected archive origin')
    return f'https://github.com/{current}{suffix}'

def digest(data):
    return hashlib.sha256(data).hexdigest()

def verified_members(data, record):
    if len(data) != record['bytes'] or digest(data) != record['sha256']:
        raise ValueError('Archive size/SHA256 mismatch')
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        names = archive.namelist()
        if len(set(names)) != len(names):
            raise ValueError('Duplicate archive member')
        for info in archive.infolist():
            name = info.filename
            p = PurePosixPath(name)
            if (p.is_absolute() or '..' in p.parts or '\\' in name or ':' in name
                    or not name or name.endswith('/') or stat.S_ISLNK(info.external_attr >> 16)):
                raise ValueError('Unsafe archive member: ' + name)
        inventory_name = '_provenance/inventory.json'
        inventory = json.loads(archive.read(inventory_name))
        members = inventory['files']
        expected = {m['path'] for m in members}
        if len(expected) != len(members) or set(names) != expected | {inventory_name}:
            raise ValueError('Archive inventory does not cover exactly all members')
        result = {inventory_name: archive.read(inventory_name)}
        for item in members:
            raw = archive.read(item['path'])
            if len(raw) != item['bytes'] or digest(raw) != item['sha256']:
                raise ValueError('Member checksum mismatch: ' + item['path'])
            result[item['path']] = raw
        return result

def restore(data, record, destination):
    members = verified_members(data, record)
    destination = destination.resolve()
    # Check the entire destination before writing anything. Never overwrite
    # differing results or follow an existing symlink outside this destination.
    for name, raw in members.items():
        target = destination / name
        if not target.resolve().is_relative_to(destination):
            raise ValueError('Destination escapes archive root')
        if target.exists() and (not target.is_file() or target.read_bytes() != raw):
            raise ValueError('Existing destination differs: ' + name)
    for name, raw in members.items():
        target = destination / name
        target.parent.mkdir(parents=True, exist_ok=True)
        if not target.exists():
            target.write_bytes(raw)
    return len(members)

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('batch', help='Batch directory name, or all')
    p.add_argument('--local-dir', type=Path, help='Use already downloaded ZIP files; no network')
    p.add_argument('--verify-only', action='store_true')
    args = p.parse_args()
    index = json.loads((ROOT/'docs/evidence/archives.json').read_text(encoding='utf-8'))
    records = [r for r in index['archives'] if args.batch in ('all', r['batch'])]
    if not records:
        p.error('Unknown batch')
    if not args.local_dir:
        project = json.loads((ROOT/'internal/buildinfo/repository.json').read_text(encoding='utf-8'))
        current = current_repository(project['id'], project['names'][0])
    for record in records:
        if args.local_dir:
            data = (args.local_dir/record['name']).read_bytes()
        else:
            url = archive_url(record, index['releaseTag'], project['names'], current)
            with urllib.request.urlopen(url, timeout=60) as response:
                data = response.read(record['bytes'] + 1)
        destination = ROOT/'artifacts/evidence'/record['batch']
        if args.verify_only:
            count = len(verified_members(data, record))
        else:
            count = restore(data, record, destination)
        print(f"{record['batch']}: verified {count} members" + ('' if args.verify_only else f'; {destination}'))

if __name__ == '__main__':
    main()
