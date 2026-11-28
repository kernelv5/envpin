import sys, glob
sys.path.insert(0, sys.argv[1])
import yaml
for f in sorted(glob.glob(r'C:\path\to\envpin\.github\ISSUE_TEMPLATE\*.yml')):
    d = yaml.safe_load(open(f, encoding='utf-8'))
    ids = [b.get('id') for b in d.get('body', [])] if isinstance(d, dict) and 'body' in d else None
    print(__import__('os').path.basename(f), 'OK', sorted(d.keys()), 'body ids:', ids)
    if 'body' in d:
        assert len(ids) - ids.count(None) == len(set(i for i in ids if i)), 'duplicate ids'
