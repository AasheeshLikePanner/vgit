# Cold scrubs while segments are rendering

When at least two segment slots in one renderer are occupied on Linux,
a direct single-frame scrub from an original local, progressive 1920×1080
8-bit 4:2:0 H.264 source uses two video decoder threads for that input. This
applies only when the renderer has at least three slots. It does not queue
scrubs, change segment or export settings, or touch prepared frames, proxies,
URLs or solo scrubs.

## Why this is narrow

One shared 9-vCPU Linux host, FFmpeg 7.1.6, Go GOMAXPROCS=2: an authored
96-frame, five-track FCP7 XML control used three 1080p Adobe lesson clips
and two audio stems. Sixteen simultaneous HTTP calls requested six distinct
source frames and two mixed A/V segments, two callers per key. Browser output
was 960×540. Media and probe metadata were warm, but each wave had a fresh
output cache.

In the first baseline series, probes took a median 14 µs (max 178 µs). All
six JPEG FFmpeg jobs started within 29 ms of the wave. Median time in the
FFmpeg process was 1.83 s per JPEG and 4.12 s per segment, including input
seek, decode, filters and encoding. Eight simultaneous FFmpeg version-only
calls had group medians of 133–215 ms across three groups. This does not
isolate pure codec CPU cost.

In the second alternating A/B/B/A/A/B experiment, aggregate CPU time for
the six JPEG jobs on the unmodified baseline was 13.39, 11.05 and 11.42
seconds per wave, versus 8.64, 8.21 and 7.97 for two-thread scrub inputs
when two segment slots were occupied. Per-wave HTTP median: baseline
2.62/1.77/1.88 s, candidate 1.26/1.28/1.13 s. The ranges for the slowest
request overlapped (3.23–4.11 s versus 3.11–4.18 s). No capacity or tail
latency improvement is established by these six shared-host samples.

A permanent one-thread cap was rejected: a solo editor's late two-source
blend took a median 1.80 s instead of 1.09 s. The contention hint preserves
the original behavior for solo scrubs and unmeasured input formats.
Comparisons required exact JPEG bytes and identical decoded pictures, PCM
and timing relative to an independent serial renderer. They are offline
FFmpeg/VGit measurements, not Adobe native render evidence.

Focused regression: go test ./play -run '^TestBusyScrubDecoder' -count=3
