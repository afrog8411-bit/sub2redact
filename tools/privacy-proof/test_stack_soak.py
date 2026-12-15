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

class ResourceTests(unittest.TestCase):
    @patch('stack_resources.subprocess.check_output')
    @patch.object(Path, 'read_text')
    def test_only_owned_cgroup(self, read, inspect):
        from stack_resources import pg_group
        cid = 'a' * 64
        inspect.return_value = f'{cid} 345\n'
        for path in (f'docker/{cid}', f'system.slice/docker-{cid}.scope'):
            read.return_value = f'0::/{path}\n'
            self.assertEqual(pg_group(cid), (345, Path('/sys/fs/cgroup') / path))
        read.return_value = '0::/\n'
        with self.assertRaisesRegex(RuntimeError, 'mismatch'):
            pg_group(cid)

    @patch('stack_resources.socket.create_connection')
    def test_redis_info(self, connect):
        from io import BytesIO
        from stack_resources import redis_usage
        client = connect.return_value.__enter__.return_value
        body = b'used_memory_rss:2097152\r\nused_cpu_user:2.3\r\nused_cpu_sys:0.7\r\n'
        client.makefile.return_value = BytesIO(f'${len(body)}\r\n'.encode() + body + b'\r\n')
        self.assertEqual(redis_usage(6789), (2, 3))
        connect.assert_called_once_with(('127.0.0.1', 6789), timeout=1)
        client.makefile.return_value = BytesIO(b'$50\r\nshort')
        with self.assertRaisesRegex(ValueError, 'truncated'):
            redis_usage(6789)

    @patch('sys.platform', 'linux')
    @patch('stack_resources.pg_group', return_value=(456, Path('group')))
    @patch('stack_resources.os.sysconf', create=True, return_value=100)
    @patch('stack_resources.os.sched_getaffinity', create=True, return_value={0, 1, 2})
    @patch('stack_resources.time.monotonic', side_effect=[10, 12, 14])
    @patch('stack_resources.redis_usage', side_effect=[(3, 1), (3, 2), KeyError('used_cpu_sys')])
    @patch.object(Path, 'read_bytes')
    @patch.object(Path, 'read_text')
    def test_resource_totals(self, read, stat, *_):
        from stack_resources import Resources
        read.side_effect = ['MemTotal: 3072 kB\n', 'usage_usec 1000000', '2097152',
                            'usage_usec 1500000', '2097152', 'usage_usec 1500000', '2097152']
        prefix = b'123 (a ) b) S ' + b'0 ' * 10
        stat.side_effect = [prefix + b'75 25', prefix + b'225 75', prefix + b'225 75']
        resources = Resources(SimpleNamespace(pid=123), 6789, 'fake')
        resources.record(dict(current_mib=1))
        resources.record(dict(current_mib=1))
        self.assertEqual(resources.report['mem_total_mib'], 3)
        self.assertEqual(resources.report['affinity']['gateway'], [0, 1, 2])
        first, last = resources.report['samples']
        self.assertIsNone(first['total']['cpu_pct'])
        self.assertEqual(last['total'], dict(memory_mib=6, cpu_s=6.5, cpu_delta_s=3.5, cpu_pct=175))
        with self.assertRaisesRegex(RuntimeError, 'Redis INFO.*used_cpu_sys'):
            resources.record(dict(current_mib=1))
