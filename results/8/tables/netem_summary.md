# Управляемая деградация сети tc/netem

| profile | netem_args | lookup_ok | lookup_med_ms | lookup_p95_ms | file_64k_ok | goodput_med_kib_s |
|---|---|---|---|---|---|---|
| baseline |  | 30 | 3.00 | 4.00 | 5/5 | 2782.6 |
| delay_25ms | delay 25ms 5ms | 30 | 332.00 | 488.65 | 5/5 | 17.1 |
| loss_2pct | delay 10ms loss 2% | 30 | 424.00 | 1422.35 | 5/5 | 19.1 |
| degraded | delay 50ms 10ms loss 5% | 30 | 1797.50 | 2922.20 | 3/5 | 5.9 |
