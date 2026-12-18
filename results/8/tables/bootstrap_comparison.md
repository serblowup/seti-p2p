# Сравнение bootstrap-схем (N=20, K=4, ALPHA=3)

| scheme | conv_ok | conv_med_ms | conv_mean_ms | avg_contacts | avg_buckets | nondegen | lookup_ok | rpcs_mean | iters_mean | dur_med_ms | dur_p95_ms |
|---|---|---|---|---|---|---|---|---|---|---|---|
| star | 5/5 | 12068.0 | 13108.8 | 8.2 | 4.4 | true | 30/30 | 6.57 | 2.20 | 3.00 | 4.00 |
| ring | 5/5 | 11833.0 | 11835.4 | 10.25 | 4.35 | true | 30/30 | 6.53 | 2.23 | 3.00 | 5.00 |
| tree | 5/5 | 12066.0 | 13079.0 | 8.65 | 4.25 | true | 30/30 | 6.63 | 2.23 | 3.00 | 4.00 |
| multi-seed | 5/5 | 11865.0 | 12373.4 | 8.8 | 4.4 | true | 30/30 | 6.83 | 2.30 | 3.00 | 4.55 |
