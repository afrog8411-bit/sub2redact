import socket
import subprocess
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from stack_soak import probe_redis, sample


class GatewayMemory(unittest.TestCase):
    @patch('sys.platform', 'linux')
    def test_linux_gateway_rss_in_mib(self):
        status = b'Name:\t\xff\nVmPeak: 99999 kB\nVmHWM: 4096 kB\nVmRSS: 1536 kB\n'
        with patch.object(Path, 'read_bytes', autospec=True, return_value=status) as read:
            self.assertEqual(sample(SimpleNamespace(pid=123)), dict(current_mib=1.5, peak_mib=4))
            read.assert_called_once_with(Path('/proc/123/status'))

    @patch('sys.platform', 'linux')
    def test_missing_or_invalid_linux_rss(self):
        for status in (b'VmRSS: 512 kB', b'VmRSS: 1 MB\nVmHWM: 2048 kB'):
            with patch.object(Path, 'read_bytes', return_value=status), self.assertRaises(ValueError):
                sample(SimpleNamespace(pid=123))

    @unittest.skipUnless(sys.platform in ('linux', 'win32'), 'unsupported platform')
    def test_live_child(self):
        with subprocess.Popen([sys.executable, '-c', 'print(1, flush=True); input()'],
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE) as app:
            try:
                # Wait for the interpreter to initialize before measuring.
                self.assertEqual(app.stdout.readline().strip(), b'1')
                result = sample(app)
                self.assertGreater(result['current_mib'], 0)
                self.assertGreaterEqual(result['peak_mib'], result['current_mib'])
            finally:
                app.communicate(b'\n', timeout=5)


class RedisProbe(unittest.TestCase):
    def test_ping(self):
        for reply in (b'+PONG\r\n', b'-ERR bad\r\n'):
            client, server = socket.socketpair()
            with client, server:
                client.settimeout(2)
                server.settimeout(2)
                server.sendall(reply)
                if reply.startswith(b'+'):
                    probe_redis(client, self.assertTrue)
                else:
                    with self.assertRaisesRegex(AssertionError, 'redis ping'):
                        probe_redis(client, self.assertTrue)
                with server.makefile('rb') as stream:
                    self.assertEqual(stream.read(14), b'*1\r\n$4\r\nPING\r\n')
