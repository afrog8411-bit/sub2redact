"""Linux smoke and soak only. Does not qualify desktop clients or rollback."""
import argparse
import json
import math
import re
from pathlib import Path

from verify_release import CLI, digest, pairs, require, verify_backup, verify_common, verify_rollback


def finite(n):
    return type(n) in (float,int) and math.isfinite(n) and n >= 0


def verify_resources(soak):
    metrics = soak.get('resources')
    require(isinstance(metrics,dict) and set(metrics)=={'affinity','mem_total_mib','samples'}
            and finite(metrics.get('mem_total_mib')) and
            0 < metrics['mem_total_mib'] <= 4096, 'missing or unconstrained test memory')
    peers = ('runner','gateway','postgres')
    require(metrics.get('affinity') == {service:[0,1,2] for service in peers} and
            all(type(n) is int for name in peers for n in metrics['affinity'][name]),'CPU set')
    samples = metrics.get('samples')
    require(isinstance(samples,list) and len(samples) == len(soak['memory']) >= 2, 'missing resource samples')
    previous = None
    for sample, memory in zip(samples,soak['memory']):
        elapsed = sample['elapsed_s']
        require(set(sample)=={'elapsed_s','gateway','postgres','redis','total'},'unexpected resource field')
        require(finite(elapsed) and (elapsed == 0 if previous is None else elapsed > previous['elapsed_s']),
                'invalid sample time')
        require(sample['gateway']['memory_mib'] == memory['current_mib'],'inconsistent gateway RSS')
        parts = ('gateway','postgres','redis')
        for name in parts + ('total',):
            values = sample[name]
            require(set(values)=={'memory_mib','cpu_s','cpu_delta_s','cpu_pct'},'unexpected service field')
            require(all(finite(values[f]) for f in ('memory_mib','cpu_s','cpu_delta_s'))
                    and 0 < values['memory_mib'] <= metrics['mem_total_mib'], 'invalid resource reading')
            require(abs(values['cpu_delta_s'] - values['cpu_s'] + samples[0][name]['cpu_s']) <= 0.000003,
                    'invalid cumulative CPU')
            if previous is None:
                require(values['cpu_pct'] is None and values['cpu_delta_s'] == 0,'invalid CPU origin')
            else:
                delta = values['cpu_s'] - previous[name]['cpu_s']
                require(delta >= 0 and finite(values['cpu_pct']) and
                        abs(values['cpu_pct']-100*delta/(elapsed-previous['elapsed_s'])) <= .1, 'invalid CPU delta')
        for field in ('memory_mib','cpu_s','cpu_delta_s'):
            require(abs(sum(sample[n][field] for n in parts)-sample['total'][field]) <= .003,'invalid aggregate')
        previous = sample
    require(abs(samples[-1]['elapsed_s'] - soak['seconds']) < 15,'incomplete resource coverage')


def verify_linux(binary, container, duration, previous=None, rollback=None):
    current = digest(binary)
    smoke, long = [json.loads(path.read_bytes(), object_pairs_hook=pairs)
                   for path in (container, duration)]
    verify_common(smoke, long, current)
    require(re.fullmatch('sha256:[0-9a-f]{64}', smoke.get('container_image') or '') and
            all(smoke.get(k) is False for k in CLI) and smoke.get('proxy') is None and smoke.get('rollback') is None
            and smoke.get('release_image') is True and long['container_image'] is None, 'wrong execution modes')
    verify_backup(smoke,31)
    verify_resources(long['soak'])
    require((previous is None) == (rollback is None),'provide both rollback evidence and previous binary')
    if previous is not None:
        record = json.loads(rollback.read_bytes(),object_pairs_hook=pairs)
        prior = digest(previous)
        require(prior != current and record.get('executable_sha256') == current
                and record.get('build') == smoke.get('build') and record.get('container_image') is None
                and record.get('markers_absent') is True and record.get('migrations') == smoke['migrations']
                and record.get('storage') == smoke['storage'], 'wrong rollback build')
        verify_rollback(record,prior)
        verify_backup(record,37)
    return current


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ('binary', 'container', 'duration'):
        parser.add_argument(name, type=Path)
    parser.add_argument('--previous', type=Path)
    parser.add_argument('--rollback', type=Path)
    print('Linux isolated checks:', verify_linux(**vars(parser.parse_args())))
