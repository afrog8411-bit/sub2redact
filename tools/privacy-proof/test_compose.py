import unittest
from verify_compose import verify


class ComposeCheck(unittest.TestCase):
    def setUp(self):
        self.services = {}
        self.config = dict(name='sub2redact', services=self.services, volumes={})
        for name in ('sub2api', 'redis', 'postgres'):
            volume = name + '_data'
            self.config['volumes'][volume] = dict(name='sub2redact_' + volume)
            self.services[name] = dict(container_name='sub2redact-' + name,
                                       volumes=[dict(type='volume', source=volume)])
        self.gateway = self.services['sub2api']
        self.gateway.update(container_name='sub2redact-gateway', image='sub2redact:local',
                            build=dict(context='.'), environment=dict(GATEWAY_CHAT_PRIVACY_PILOT='true',
                            GATEWAY_PRIVACY_WORDS_FILE='/run/sub2redact/words.json'),
                            ports=[dict(host_ip='127.0.0.1', published='18080', target=8080)])
        self.gateway['volumes'].append(dict(type='bind', source='/tmp/fixture.json',
            target='/run/sub2redact/words.json', read_only=True))
        verify(self.config, False, True)

    def test_public_port(self):
        self.gateway['ports'][0]['host_ip'] = '0.0.0.0'
        with self.assertRaises(ValueError):
            verify(self.config, False, True)

    def test_writable_words(self):
        self.gateway['volumes'][1]['read_only'] = False
        with self.assertRaises(ValueError):
            verify(self.config, False, True)

    def test_shared_db(self):
        self.config['volumes']['postgres_data']['name'] = 'deploy_postgres_data'
        with self.assertRaises(ValueError):
            verify(self.config, False, True)
