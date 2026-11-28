import xml.etree.ElementTree as ET,re
for f in ['logo','icon']:
    p=f'docs/assets/{f}.svg'; s=open(p,encoding='utf8').read()
    r=ET.fromstring(s); print(f,r.tag,r.attrib.get('viewBox'),r.attrib.get('width'),r.attrib.get('height'))
    print(' script' ,'<script' in s.lower(),'http refs',re.findall(r'https?://[^"\' )]+',s),'import','@import' in s,'href' in s,'url(' in s,'foreignObject' in s,re.findall(r' on\w+=',s))
