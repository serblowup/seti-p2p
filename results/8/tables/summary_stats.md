# Сводная статистическая таблица этапа 8 (E8-5, E8-7)

| scenario | metric | unit | time_base | n | n_ok | success_rate | min | q25 | median | q75 | mean | std | max | p95 | outliers_iqr |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| S1 convergence (star) | convergence_ms | ms | monotonic_ns | 5 | 5 | 100.0% | 11657.0 | 11838.0 | 12068.0 | 14987.0 | 13108.8 | 1723.9 | 14994.0 | N/A (n<20) | 0 |
| S2 lookup (star) | duration_ms | ms | monotonic_ns | 30 | 30 | 100.0% | 2.00 | 3.00 | 3.00 | 3.00 | 3.10 | 0.66 | 5.00 | 4.00 | 10 |
| S2 lookup (star) | rpcs | count | n/a | 30 | 30 | 100.0% | 6.00 | 6.00 | 6.00 | 6.00 | 6.57 | 1.17 | 9.00 | 9.00 | 6 |
| S2 lookup (star) | iters | count | n/a | 30 | 30 | 100.0% | 2.00 | 2.00 | 2.00 | 2.00 | 2.20 | 0.41 | 3.00 | 3.00 | 6 |
| S1 convergence (ring) | convergence_ms | ms | monotonic_ns | 5 | 5 | 100.0% | 11823.0 | 11833.0 | 11833.0 | 11840.0 | 11835.4 | 9.3 | 11848.0 | N/A (n<20) | 0 |
| S2 lookup (ring) | duration_ms | ms | monotonic_ns | 30 | 30 | 100.0% | 3.00 | 3.00 | 3.00 | 3.75 | 3.40 | 0.72 | 5.00 | 5.00 | 4 |
| S2 lookup (ring) | rpcs | count | n/a | 30 | 30 | 100.0% | 5.00 | 6.00 | 6.00 | 6.00 | 6.53 | 1.20 | 9.00 | 9.00 | 9 |
| S2 lookup (ring) | iters | count | n/a | 30 | 30 | 100.0% | 2.00 | 2.00 | 2.00 | 2.00 | 2.23 | 0.43 | 3.00 | 3.00 | 7 |
| S1 convergence (tree) | convergence_ms | ms | monotonic_ns | 5 | 5 | 100.0% | 11659.0 | 11861.0 | 12066.0 | 14826.0 | 13079.0 | 1673.6 | 14983.0 | N/A (n<20) | 0 |
| S2 lookup (tree) | duration_ms | ms | monotonic_ns | 30 | 30 | 100.0% | 2.00 | 3.00 | 3.00 | 3.75 | 3.17 | 0.59 | 4.00 | 4.00 | 0 |
| S2 lookup (tree) | rpcs | count | n/a | 30 | 30 | 100.0% | 5.00 | 6.00 | 6.00 | 6.00 | 6.63 | 1.35 | 9.00 | 9.00 | 9 |
| S2 lookup (tree) | iters | count | n/a | 30 | 30 | 100.0% | 2.00 | 2.00 | 2.00 | 2.00 | 2.23 | 0.43 | 3.00 | 3.00 | 7 |
| S1 convergence (multi-seed) | convergence_ms | ms | monotonic_ns | 5 | 5 | 100.0% | 11659.0 | 11664.0 | 11865.0 | 12052.0 | 12373.4 | 1270.2 | 14627.0 | N/A (n<20) | 1 |
| S2 lookup (multi-seed) | duration_ms | ms | monotonic_ns | 30 | 30 | 100.0% | 2.00 | 3.00 | 3.00 | 4.00 | 3.43 | 0.68 | 5.00 | 4.55 | 0 |
| S2 lookup (multi-seed) | rpcs | count | n/a | 30 | 30 | 100.0% | 6.00 | 6.00 | 6.00 | 8.00 | 6.83 | 1.32 | 9.00 | 9.00 | 0 |
| S2 lookup (multi-seed) | iters | count | n/a | 30 | 30 | 100.0% | 2.00 | 2.00 | 2.00 | 3.00 | 2.30 | 0.47 | 3.00 | 3.00 | 0 |
| S3 tunnel/messages | tunnel_build_ms | ms | monotonic_ns | 30 | 30 | 100.0% | 15.49 | 15.63 | 16.02 | 16.42 | 16.23 | 0.77 | 18.29 | 17.90 | 3 |
| S3 tunnel/messages | first_message_ms | ms | monotonic_ns | 30 | 30 | 100.0% | 21.35 | 22.19 | 22.81 | 23.73 | 22.93 | 1.00 | 24.64 | 24.56 | 0 |
| S3 tunnel/messages | established_message_ms | ms | monotonic_ns | 30 | 30 | 100.0% | 5.83 | 6.15 | 6.36 | 6.75 | 6.48 | 0.44 | 7.39 | 7.27 | 0 |
| S4 keeper_failure | find_value_duration_ms | ms | monotonic_ns | 10 | 10 | 100.0% | 3.00 | 4.00 | 5.00 | 5.00 | 4.70 | 0.95 | 6.00 | N/A (n<20) | 0 |
| S5 lookup_candidate_failure | find_node_duration_ms | ms | monotonic_ns | 10 | 10 | 100.0% | 2.00 | 3.00 | 4.00 | 5.00 | 3.90 | 1.10 | 5.00 | N/A (n<20) | 0 |
| S6 relay_failure (pool_switch) | detect_ms | ms | monotonic_ns | 10 | 10 | 100.0% | 1.62 | 1.73 | 1.95 | 2.13 | 1.97 | 0.29 | 2.54 | N/A (n<20) | 0 |
| S6 relay_failure (pool_switch) | switch_ms | ms | monotonic_ns | 10 | 10 | 100.0% | 0.00 | 6.00 | 6.55 | 7.13 | 6.02 | 2.20 | 7.64 | N/A (n<20) | 1 |
| S6 relay_failure (pool_switch) | total_ms | ms | monotonic_ns | 10 | 10 | 100.0% | 7.48 | 8.16 | 8.71 | 9.72 | 10.44 | 5.57 | 26.12 | N/A (n<20) | 1 |
| S6 relay_failure (rebuild) | detect_ms | ms | monotonic_ns | 10 | 9 | 90.0% | 1.63 | 1.67 | 1.71 | 1.87 | 1.84 | 0.32 | 2.65 | N/A (n<20) | 1 |
| S6 relay_failure (rebuild) | recovery_ms | ms | monotonic_ns | 10 | 9 | 90.0% | 21.43 | 21.84 | 22.27 | 23.34 | 22.48 | 0.85 | 23.67 | N/A (n<20) | 0 |
| S6 relay_failure (rebuild) | total_ms | ms | monotonic_ns | 10 | 9 | 90.0% | 23.39 | 23.87 | 24.22 | 25.13 | 24.35 | 0.73 | 25.36 | N/A (n<20) | 0 |
| S7 file (1KiB) | duration_ms | ms | monotonic_ns | 5 | 5 | 100.0% | 13.00 | 13.00 | 13.00 | 13.00 | 13.20 | 0.45 | 14.00 | N/A (n<20) | 1 |
| S7 file (1KiB) | goodput_kib_s | KiB/s | monotonic_ns | 5 | 5 | 100.0% | 71.4 | 76.9 | 76.9 | 76.9 | 75.8 | 2.5 | 76.9 | N/A (n<20) | 1 |
| S7 file (1KiB) | overhead_ratio | ratio | n/a | 5 | 5 | 100.0% | 0.799 | 0.803 | 0.805 | 0.807 | 0.805 | 0.004 | 0.809 | N/A (n<20) | 0 |
| S7 file (64KiB) | duration_ms | ms | monotonic_ns | 5 | 5 | 100.0% | 23.00 | 23.00 | 24.00 | 24.00 | 23.60 | 0.55 | 24.00 | N/A (n<20) | 0 |
| S7 file (64KiB) | goodput_kib_s | KiB/s | monotonic_ns | 5 | 5 | 100.0% | 2666.7 | 2666.7 | 2666.7 | 2782.6 | 2713.0 | 63.5 | 2782.6 | N/A (n<20) | 0 |
| S7 file (64KiB) | overhead_ratio | ratio | n/a | 5 | 5 | 100.0% | 0.344 | 0.344 | 0.344 | 0.344 | 0.344 | 0.000 | 0.344 | N/A (n<20) | 0 |
| S7 file (256KiB) | duration_ms | ms | monotonic_ns | 5 | 5 | 100.0% | 75.00 | 76.00 | 76.00 | 77.00 | 76.40 | 1.14 | 78.00 | N/A (n<20) | 0 |
| S7 file (256KiB) | goodput_kib_s | KiB/s | monotonic_ns | 5 | 5 | 100.0% | 3282.1 | 3324.7 | 3368.4 | 3368.4 | 3351.4 | 49.8 | 3413.3 | N/A (n<20) | 0 |
| S7 file (256KiB) | overhead_ratio | ratio | n/a | 5 | 5 | 100.0% | 0.340 | 0.341 | 0.341 | 0.341 | 0.341 | 0.000 | 0.341 | N/A (n<20) | 1 |
| S7 file (1MiB) | duration_ms | ms | monotonic_ns | 5 | 5 | 100.0% | 249.00 | 278.00 | 279.00 | 279.00 | 273.40 | 13.72 | 282.00 | N/A (n<20) | 2 |
| S7 file (1MiB) | goodput_kib_s | KiB/s | monotonic_ns | 5 | 5 | 100.0% | 3631.2 | 3670.2 | 3670.2 | 3683.4 | 3753.5 | 201.6 | 4112.4 | N/A (n<20) | 2 |
| S7 file (1MiB) | overhead_ratio | ratio | n/a | 5 | 5 | 100.0% | 0.340 | 0.340 | 0.340 | 0.340 | 0.340 | 0.000 | 0.340 | N/A (n<20) | 0 |
| S8 relay_profile (random) | attempt_duration_ms | ms | monotonic_ns | 30 | 1 | 3.3% | 0.00 | 0.00 | 0.00 | 1.00 | 0.73 | 2.20 | 12.00 | 1.55 | 1 |
| S8 relay_profile (rating) | attempt_duration_ms | ms | monotonic_ns | 30 | 30 | 100.0% | 12.00 | 13.00 | 13.00 | 13.00 | 13.07 | 0.98 | 17.00 | 14.00 | 13 |
| S10 sybil_bucket (off) | capture_pct | pct | n/a | 20 | 20 | 100.0% | 100.0 | 100.0 | 100.0 | 100.0 | 100.0 | 0.0 | 100.0 | 100.0 | 0 |
| S10 eclipse_lookup (off) | duration_ms | ms | monotonic_ns | 30 | 17 | 56.7% | 0.00 | 0.00 | 2.00 | 2.00 | 1.23 | 1.17 | 3.00 | 3.00 | 0 |
| S10 eclipse_lookup (off) | rpcs | count | n/a | 30 | 17 | 56.7% | 4.00 | 4.00 | 4.00 | 6.00 | 4.87 | 1.11 | 8.00 | 6.00 | 0 |
| S10 sybil_bucket (on) | capture_pct | pct | n/a | 20 | 20 | 100.0% | 25.0 | 25.0 | 25.0 | 25.0 | 25.0 | 0.0 | 25.0 | 25.0 | 0 |
| S10 eclipse_lookup (on) | duration_ms | ms | monotonic_ns | 30 | 27 | 90.0% | 2.00 | 3.00 | 3.50 | 4.00 | 3.67 | 1.09 | 6.00 | 6.00 | 3 |
| S10 eclipse_lookup (on) | rpcs | count | n/a | 30 | 27 | 90.0% | 12.00 | 12.00 | 13.00 | 15.00 | 14.33 | 3.12 | 24.00 | 21.10 | 3 |
