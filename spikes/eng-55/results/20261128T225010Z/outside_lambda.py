import gzip,json,re,collections
def q(v,p):
    v=sorted(v); return v[max(0,min(len(v)-1,int(len(v)*p+0.999999)-1))] if v else float('nan')
ev=json.load(gzip.open('logs-next.json.gz'))['events']
streams=collections.defaultdict(list)
for e in ev: streams[e['logStreamName']].append(e)
rep=re.compile(r'Duration: ([\d.]+) ms.*Memory Size: (\d+) MB.*?(?:Init Duration: ([\d.]+) ms)?\s*$')
byclient={}
for s in streams.values():
    s.sort(key=lambda e:(e['timestamp'],e.get('ingestionTime',0)))
    pending=[]
    for e in s:
        m=e['message'].strip()
        if m.startswith('{"level":"info","msg":"backend call"'):
            pending.append(json.loads(m))
        elif m.startswith('REPORT'):
            r=rep.search(m)
            for j in pending:
                if j.get('client_request_id'): byclient[j['client_request_id']]=(float(r[1]),r[3] and float(r[3]))
            pending=[]
s=[json.loads(l) for l in gzip.open('samples.jsonl.gz','rt')]
agg=collections.defaultdict(list); first=collections.defaultdict(list)
for x in s:
    if x['requestId'] in byclient:
        dur,init=byclient[x['requestId']]
        agg[x['label']].append(x['ttfbMs']-dur-(init or 0))
print("matched",sum(len(v) for v in agg.values()),"of",len(s))
for l,v in sorted(agg.items()): print(f"{l:25s} outside-Lambda p50={q(v,.5):6.1f} p95={q(v,.95):6.1f} n={len(v)}")
# warm series: TTFB over sample index
w=[x['ttfbMs'] for x in s if x['label']=='small/next-2048/warm']
print('small/2048 warm first10',[round(t) for t in w[:10]],'min',round(min(w)))
