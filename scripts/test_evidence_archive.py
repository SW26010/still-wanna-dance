import hashlib
import importlib.util
import io
import json
import tempfile
import unittest
import zipfile
from contextlib import contextmanager
from email.message import Message
from pathlib import Path
from unittest.mock import patch
from urllib.error import HTTPError
from urllib.response import addinfourl

spec = importlib.util.spec_from_file_location('archive', Path(__file__).with_name('evidence_archive.py'))
archive = importlib.util.module_from_spec(spec)
spec.loader.exec_module(archive)

@contextmanager
def metadata_requests(*replies):
    # Exercise urllib's real redirect and error handlers without network access.
    calls = []
    def respond(request):
        calls.append(request.full_url)
        status, data = replies[len(calls) - 1]
        headers = Message()
        if 300 <= status < 400:
            headers['Location'] = data
        response = addinfourl(io.BytesIO(json.dumps(data).encode()), headers, request.full_url, status)
        response.msg = 'test response'
        return response
    with patch.object(archive.urllib.request.HTTPSHandler, 'https_open', side_effect=respond), \
         patch.object(archive.urllib.request.HTTPHandler, 'http_open', side_effect=AssertionError('Unexpected HTTP request')):
        yield calls

def fixture(name='docs/evidence/trial.json', content=b'{"result":"failure"}\n'):
    output = io.BytesIO()
    with zipfile.ZipFile(output, 'w') as z:
        z.writestr(name, content)
        z.writestr('_provenance/inventory.json', json.dumps({'files':[{'path':name,'bytes':len(content),'sha256':hashlib.sha256(content).hexdigest()}]}))
    raw = output.getvalue()
    return raw, {'bytes':len(raw),'sha256':hashlib.sha256(raw).hexdigest()}

class EvidenceArchiveTests(unittest.TestCase):
    def test_transfer_resolves_once_and_uses_the_original_archive_tag(self):
        project = json.loads((archive.ROOT/'internal/buildinfo/repository.json').read_text(encoding='utf-8'))
        index = json.loads((archive.ROOT/'docs/evidence/archives.json').read_text(encoding='utf-8'))
        current = 'new-owner/renamed.project'
        with metadata_requests((200, {'id': int(project['id']), 'full_name': current})) as calls:
            self.assertEqual(archive.current_repository(project['id'], project['names'][0]), current)
            self.assertEqual(calls, ['https://api.github.com/repositories/' + project['id']])
        for record in index['archives']:
            tag = record.get('releaseTag', index['releaseTag'])
            url = archive.archive_url(record, index['releaseTag'], project['names'], current)
            self.assertEqual(url, f"https://github.com/{current}/releases/download/{tag}/{record['name']}")
        for change in [{'url': 'https://github.com/other/project'}, {'name': '../other.zip'}, {'releaseTag': '..'}]:
            with self.assertRaises(ValueError):
                archive.archive_url({**record, **change}, index['releaseTag'], project['names'], current)

    def test_repository_lookup_only_falls_back_for_missing_route(self):
        for status in (403, 404, 410, 429, 503):
            with metadata_requests((status, {}), (200, {'id': 8, 'full_name': 'new/project'})) as calls:
                if status in (404, 410):
                    self.assertEqual(archive.current_repository('8', 'old/project'), 'new/project')
                    self.assertEqual(calls, ['https://api.github.com/repositories/8', 'https://api.github.com/repos/old/project'])
                else:
                    with self.assertRaises(HTTPError):
                        archive.current_repository('8', 'old/project')
                    self.assertEqual(len(calls), 1)

    def test_named_lookup_follows_three_metadata_redirects_without_query(self):
        api = 'https://api.github.com'
        with metadata_requests(
            (410, {}), (301, '/repos/next/project?ignored=1'), (307, api + '/repositories/8'),
            (308, '/repos/new/project'), (200, {'id': 8, 'full_name': 'new/project'}),
        ) as calls:
            self.assertEqual(archive.current_repository('8', 'old/project'), 'new/project')
            self.assertEqual(calls, [api + path for path in (
                '/repositories/8', '/repos/old/project', '/repos/next/project', '/repositories/8', '/repos/new/project',
            )])

    def test_rejects_unsafe_metadata_redirects_before_next_request(self):
        for target in (
            'http://api.github.com/repos/new/project', '//api.github.com.invalid/repos/new/project',
            'https://user@api.github.com/repos/new/project', 'https://api.github.com:8443/repos/new/project',
            '/repositories/1', '/repos/new/project/releases', '/repos/new%2Fproject', '/repos/new/project#fragment',
        ):
            with self.subTest(target=target), metadata_requests((302, '/repos/next/project'), (303, target)) as calls:
                with self.assertRaises(HTTPError):
                    archive.current_repository('8', 'old/project')
                self.assertEqual(calls, ['https://api.github.com/repositories/8', 'https://api.github.com/repos/next/project'])

    def test_stops_before_fourth_metadata_redirect(self):
        with metadata_requests(*[(301, f'/repos/owner/project-{i}') for i in range(4)]) as calls:
            with self.assertRaises(HTTPError):
                archive.current_repository('8', 'old/project')
            self.assertEqual(len(calls), 4)

    def test_repository_lookup_rejects_wrong_id_or_invalid_name(self):
        for project in [{'id': 7, 'full_name': 'owner/repo'}, {'id': 8, 'full_name': 'owner/..'}]:
            with metadata_requests((404, {}), (301, '/repos/owner/repo'), (200, project)):
                with self.assertRaisesRegex(ValueError, 'identity'):
                    archive.current_repository('8', 'old/project')

    def test_corruption_and_traversal_rejected(self):
        raw, record = fixture()
        with self.assertRaisesRegex(ValueError, 'SHA256'):
            archive.verified_members(raw[:-1], record)
        raw, record = fixture('../outside')
        with self.assertRaisesRegex(ValueError, 'Unsafe'):
            archive.verified_members(raw, record)

    def test_restore_preserves_failure_and_refuses_overwrite(self):
        raw, record = fixture()
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self.assertEqual(archive.restore(raw, record, root), 2)
            self.assertEqual(archive.restore(raw, record, root), 2)
            target = root/'docs/evidence/trial.json'
            self.assertIn(b'failure', target.read_bytes())
            target.write_bytes(b'local work')
            with self.assertRaisesRegex(ValueError, 'differs'):
                archive.restore(raw, record, root)
            self.assertEqual(target.read_bytes(), b'local work')

if __name__=='__main__':unittest.main()
