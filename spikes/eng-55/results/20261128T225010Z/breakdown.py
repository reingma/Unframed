import gzip,json,re,statistics as st,collections
def q(v,p):
    v=sorted(v); 
    return v[max(0,min(len(v)-1,int(len(v)*p+0.999999)-1))] if v else float('nan')
def show(name,v): print(f"{name:45s} n={len(v):4d} p50={q(v,.5):8.1f} p95={q(v,.95):8.1f} max={max(v) if v else 0:8.1f}")
rep=re.compile(r'Duration: ([\d.]+) ms.*Memory Size: (\d+) MB.*?(?:Init Duration: ([\d.]+) ms)?\s*$')
for fn,f in [('next','logs-next.json.gz'),('go','logs-go.json.gz')]:
    ev=json.load(gzip.open(f))['events']
    d=collections.defaultdict(list); msgs=collections.Counter(); calls=collections.defaultdict(list); inv=collections.defaultdict(list)
    for e in ev:
        m=e['message'].strip()
        if m.startswith('REPORT'):
            r=rep.search(m)
            if not r: continue
            dur,mem,init=float(r[1]),r[2],r[3]
            if init: d[(mem,'cold init')].append(float(init)); d[(mem,'cold duration')].append(dur)
            else: d[(mem,'warm duration')].append(dur)
        elif m.startswith('{'):
            try: j=json.loads(m)
            except: continue
            msgs[j.get('msg')]+=1
            if j.get('msg')=='backend call': calls[j['path'].split('/')[1] if '/' in j['path'] else j['path']].append(j['duration_ms'])
            if j.get('msg')=='invoke':
                inv['cold' if j['cold'] else 'warm', 'pointer'].append(j['pointer_ms']); inv['cold' if j['cold'] else 'warm','handler'].append(j['handler_ms'])
            if j.get('msg')=='init': inv['init','init_ms'].append(j['init_ms']); inv['init','pointer'].append(j['pointer_ms']); inv['init','load'].append(j['load_ms'])
        else: msgs[m[:30]]+=1
    print('==',fn, len(ev)); 
    for k in sorted(d): show(f"{fn} {k}",d[k])
    for k in sorted(calls): show(f"{fn} backend call {k}",calls[k])
    for k in sorted(inv): show(f"{fn} {k}",inv[k])
    print(msgs.most_common(12))
s=[json.loads(l) for l in gzip.open('samples.jsonl.gz','rt')]
by=collections.defaultdict(list)
for x in s: by[x['label']].append(x)
for l,v in sorted(by.items()):
    print(l, 'pops',collections.Counter(x['cfPop'] for x in v).most_common(3),'reused',sum(x['connReused'] for x in v),'xcache',collections.Counter(x['xCache'] for x in v).most_common(2), 'bytes', v[0]['bytes'])
