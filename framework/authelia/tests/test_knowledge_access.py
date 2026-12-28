"""Check the native Mesh verifier capability; no cluster or credentials needed."""
import pathlib
import unittest

import yaml


class KnowledgeAccess(unittest.TestCase):
    def test_receivers_only(self):
        path = pathlib.Path(__file__).resolve().parents[1] / '.olares/config/cluster/access/auth-access.yaml'
        objects = {item['metadata']['name']: item for item in yaml.safe_load_all(path.read_text())}
        cap = next(c for c in objects['auth-api']['spec']['capabilities'] if c['name'] == 'knowledge-principal')
        self.assertEqual((cap['method'], cap['path'], cap['pathType']), ('POST', '/api/knowledge/principal', 'Exact'))
        self.assertEqual(cap['allowedSources'], [
            dict(type='Platform', namespace='os-framework', application='files', serviceAccount='files-server'),
            dict(type='Platform', namespace='os-framework', application='search3', serviceAccount='search3-server'),
        ])
        grants = [obj['spec']['system'] for obj in objects.values() if obj['kind'] == 'AppAccessPolicy' and 'knowledge-principal' in obj['spec']['system']['capabilities']]
        self.assertEqual(len(grants), 2)
        self.assertEqual({grant['source']['serviceAccount'] for grant in grants}, {'files-server', 'search3-server'})
        self.assertTrue(all(grant['targetRef'] == 'auth-api' for grant in grants))
        self.assertIn('user-assertion-keys', objects['files-auth-access']['spec']['system']['capabilities'])


if __name__ == '__main__':
    unittest.main()
