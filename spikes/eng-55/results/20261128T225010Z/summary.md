| label | n | errors | p50 TTFB ms | p95 TTFB ms | p99 TTFB ms | budget ms | result |
|---|---|---|---|---|---|---|---|
| large/next-1024/cold | 20 | 0 | 2911.3 | 3104.1 | 3130.9 | 2000 | FAIL |
| large/next-1024/hit | 200 | 0 | 14.1 | 27.9 | 41.5 | 100 | pass |
| large/next-1024/warm | 200 | 0 | 610.5 | 807.8 | 920.0 | 300 | FAIL |
| large/next-2048/cold | 20 | 0 | 2331.1 | 2585.0 | 2683.1 | 2000 | FAIL |
| large/next-2048/hit | 200 | 0 | 11.0 | 25.6 | 51.8 | 100 | pass |
| large/next-2048/warm | 200 | 0 | 538.7 | 637.4 | 681.6 | 300 | FAIL |
| small/next-1024/cold | 20 | 0 | 2727.4 | 2962.4 | 3576.3 | 2000 | FAIL |
| small/next-1024/hit | 200 | 0 | 11.7 | 21.3 | 47.8 | 100 | pass |
| small/next-1024/warm | 200 | 0 | 511.0 | 613.7 | 677.1 | 300 | FAIL |
| small/next-2048/cold | 20 | 0 | 2169.6 | 2304.7 | 2326.9 | 2000 | FAIL |
| small/next-2048/hit | 200 | 0 | 10.1 | 18.8 | 32.1 | 100 | pass |
| small/next-2048/warm | 200 | 0 | 511.7 | 616.7 | 717.2 | 300 | FAIL |
| warmup | 20 | 0 | 603.3 | 816.7 | 913.4 | - | - |
