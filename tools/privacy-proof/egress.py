"""Check decoded loopback JSON captures against synthetic markers only."""
import json


def _parts(value, depth=0):
    if depth > 12:
        raise ValueError('capture nesting limit')
    if isinstance(value, str):
        yield value
        if value.lstrip().startswith(('{', '[', '"')):
            try:
                decoded = json.loads(value)
            except json.JSONDecodeError:
                return
            yield from _parts(decoded, depth + 1)
    elif isinstance(value, dict):
        for key, child in value.items():
            yield key
            yield from _parts(child, depth + 1)
    elif isinstance(value, list):
        for child in value:
            yield from _parts(child, depth + 1)
    else:
        yield json.dumps(value, allow_nan=False)


def verify_case(case: dict, captures: list[dict]) -> dict:
    markers = case['forbidden']
    result = {'passed': False, 'count': len(captures)}
    if not isinstance(markers, list) or not markers or not all(
            isinstance(x, str) and x.strip() for x in markers):
        return result
    if case['expected'] == 'block':
        result['passed'] = not captures and case.get('blocked') is True
        return result
    if not captures or case.get('blocked'):
        return result
    seen = set()
    for body in captures:
        if not isinstance(body, dict) or not any(body.values()):
            return result
        try:
            for part in _parts(body):
                seen.update(marker for marker in markers if marker in part)
        except (ValueError, TypeError, RecursionError):
            return result
    if case['expected'] == 'control':
        result['passed'] = seen == set(markers)
    elif case['expected'] == 'send':
        result['passed'] = not seen
    return result
