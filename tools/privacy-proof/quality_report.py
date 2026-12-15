"""Summarize frozen synthetic evaluations from Go -v logs without recording any sample."""
import argparse
import hashlib
import json
import math
from pathlib import Path
import re

from verify_release import require

GROUPS = {'phone': 256, 'name': 256, 'address': 256, 'email': 256,
          'negative': 640, 'credential': 160}
COUNTERS = ('families', 'n', 'predictions', 'blocked', 'boundary', 'full_leak',
            'partial_leak', 'invalid', 'restore_errors', 'retained', 'unavailable',
            'unsupported', 'other_errors', 'panics')
HEADER = re.compile(r'independent corpus=([a-f0-9]{64}) local_model=(true|false) n=(\d+)$')


def wilson(hits, n):
    require(type(n) is int and type(hits) is int and 0 <= hits <= n, 'inconsistent denominator')
    if not n:
        return None
    z = 1.959963984540054
    p = hits/n
    center = p + z*z/(2*n)
    half = z*math.sqrt((p*(1-p)+z*z/(4*n))/n)
    denominator = 1+z*z/n
    return [round(100*max(0,(center-half)/denominator),3),round(100*min(1,(center+half)/denominator),3)]


def read_log(path, enhanced, regression):
    lines = path.read_text(encoding='utf8').splitlines()
    headers = [m.groups() for s in lines if (m:=HEADER.search(s))]
    require(len(headers)==1 and headers[0][1:]==(str(enhanced).lower(),str(sum(GROUPS.values()))),
            'incomplete or mislabelled corpus')
    values = {}
    for line in lines:
        if 'independent kind=' not in line:
            continue
        parts = dict(field.split('=',1) for field in line.split('independent ')[-1].split())
        kind = parts['kind']
        require(kind in GROUPS and kind not in values, 'duplicate or unknown category')
        row = {k:int(parts[k]) for k in COUNTERS}
        n = GROUPS[kind]
        require(row['n']==n and all(v>=0 for v in row.values()) and row['blocked']<=n,'invalid count')
        if kind=='negative':
            changed = row['changed_or_blocked'] = int(parts['changed_or_blocked'])
            row['error_ci95_percent'] = wilson(changed,n)
            ok = changed*100<=n
        elif kind=='credential':
            row['block_ci95_percent'] = wilson(row['blocked'],n)
            ok = row['blocked']==n
        else:
            row.update((key,int(parts[key])) for key in ('exact','fp','missed'))
            tp = row['exact']
            predicted = row['predictions']
            require(tp+row['missed']==n and tp+row['fp']==predicted,'inconsistent spans')
            row['precision_ci95_percent'] = wilson(tp,predicted)
            row['recall_ci95_percent'] = wilson(tp,n)
            ok = 100*tp>=95*max(n,predicted)
        row['passed'] = ok and not any(row[k] for k in COUNTERS[5:])
        values[kind] = row
    require(values.keys()==GROUPS.keys(),'missing category')
    passed = all(row['passed'] for row in values.values())
    require(any(s.startswith(('--- PASS: ' if passed else '--- FAIL: ')+'TestPrivacyIndependent (') for s in lines),
            'test outcome differs from counts')
    if regression:
        require(passed and not any(s.startswith(('FAIL','--- FAIL:')) for s in lines)
                and any(re.match(r'^ok\s+\S+/internal/privacy\s',s) for s in lines),'unsuccessful regression')
    return headers[0][0],dict(local_model=enhanced,passed=passed,groups=values)


def summarize(initial_standard, initial_enhanced, final_standard, final_enhanced):
    result = dict(schema='sub2redact-quality-v1',environment='isolated_synthetic',
                  observation='pre_forward_body_and_request_local_restoration',
                  corpus_file_sha256=hashlib.sha256((Path(__file__).resolve().parents[2]/
                      'backend/internal/privacy/independent_corpus_test.go').read_bytes()).hexdigest())
    for phase,paths in [('initial',(initial_standard,initial_enhanced)),('regression',(final_standard,final_enhanced))]:
        result[phase]={}
        for enhanced,path in enumerate(paths):
            corpus,test = read_log(path,bool(enhanced),phase=='regression')
            require(result.setdefault('corpus_digest',corpus)==corpus,'sample drift')
            result[phase]['enhanced' if enhanced else 'standard']=test
    return result


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    for field in ('initial_standard','initial_enhanced','final_standard','final_enhanced'):
        parser.add_argument(field,type=Path)
    print(json.dumps(summarize(**vars(parser.parse_args())),indent=2))
