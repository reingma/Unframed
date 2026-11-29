| label | n | errors | p50 TTFB ms | p95 TTFB ms | p99 TTFB ms | budget ms | result |
|---|---|---|---|---|---|---|---|
| large/next-1024/cold | 20 | 0 | 2292.9 | 2440.5 | 2450.8 | 2000 | FAIL |
| large/next-1024/hit | 200 | 0 | 13.5 | 26.7 | 39.2 | 100 | pass |
| large/next-1024/warm | 200 | 0 | 211.0 | 409.0 | 419.7 | 300 | FAIL |
| large/next-2048/cold | 20 | 0 | 1800.8 | 1914.6 | 2006.3 | 2000 | pass |
| large/next-2048/hit | 200 | 0 | 10.8 | 20.7 | 31.7 | 100 | pass |
| large/next-2048/warm | 200 | 0 | 203.8 | 314.5 | 409.3 | 300 | FAIL |
| small/next-1024/cold | 20 | 0 | 2134.0 | 2523.1 | 2651.8 | 2000 | FAIL |
| small/next-1024/hit | 200 | 0 | 10.2 | 17.8 | 23.1 | 100 | pass |
| small/next-1024/warm | 200 | 0 | 106.7 | 208.7 | 289.7 | 300 | pass |
| small/next-2048/cold | 20 | 0 | 1654.2 | 1771.2 | 1772.0 | 2000 | pass |
| small/next-2048/hit | 200 | 0 | 11.9 | 19.1 | 26.2 | 100 | pass |
| small/next-2048/warm | 200 | 0 | 103.5 | 204.4 | 300.7 | 300 | pass |
| warmup | 20 | 0 | 206.3 | 400.8 | 408.3 | - | - |
