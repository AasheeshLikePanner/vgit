#!/bin/bash
# Real, hard media made with ffmpeg: every file is a genuine encode, nothing faked.
# usage: gen.sh [outdir]   (needs ~2.2 GB free; 3h file and 4K ProRes are the big ones)
OUT="${1:-./media}"; mkdir -p "$OUT"; cd "$OUT" || exit 1
Q="-hide_banner -loglevel error -y"
T() { echo "[$(date +%H:%M:%S)] $1"; }
tone="sine=frequency=440:sample_rate=48000"
T cam_1080_24;  ffmpeg $Q -f lavfi -i testsrc2=s=1920x1080:r=24:d=60 -f lavfi -i $tone -t 60 -c:v libx264 -preset veryfast -crf 20 -pix_fmt yuv420p -c:a aac -shortest cam_1080_24.mp4
T hevc10_4k;    ffmpeg $Q -f lavfi -i testsrc2=s=3840x2160:r=30:d=12 -f lavfi -i $tone -t 12 -c:v libx265 -preset ultrafast -crf 24 -pix_fmt yuv420p10le -tag:v hvc1 -c:a aac -shortest hevc10_4k.mp4
T vfr;          ffmpeg $Q -f lavfi -i testsrc2=s=1280x720:r=60:d=40 -f lavfi -i $tone -t 40 -vf "setpts='PTS+0.02*sin(N)/TB',select='not(mod(n,3))+not(mod(n,7))',setpts=N/FRAME_RATE/TB*1" -fps_mode vfr -c:v libx264 -preset veryfast -c:a aac -shortest vfr.mp4
T rotated90;    ffmpeg $Q -f lavfi -i testsrc2=s=1920x1080:r=30:d=20 -f lavfi -i $tone -t 20 -c:v libx264 -preset veryfast -c:a aac -shortest base.mp4 && ffmpeg $Q -display_rotation 90 -i base.mp4 -c copy rotated90.mp4 && rm base.mp4
T interlaced;   ffmpeg $Q -f lavfi -i testsrc2=s=1920x1080:r=60000/1001:d=20 -f lavfi -i $tone -t 20 -vf "interlace=scan=tff" -c:v libx264 -preset veryfast -flags +ilme+ildct -x264opts tff=1 -c:a aac -shortest interlaced_1080i.mov
T anamorphic;   ffmpeg $Q -f lavfi -i testsrc2=s=720x480:r=30000/1001:d=20 -f lavfi -i $tone -t 20 -vf setsar=32/27 -c:v libx264 -preset veryfast -c:a aac -shortest anamorphic_ntsc.mp4
T fps120;       ffmpeg $Q -f lavfi -i testsrc2=s=1280x720:r=120:d=20 -c:v libx264 -preset veryfast -an fps120_noaudio.mp4
T fps5994;      ffmpeg $Q -f lavfi -i testsrc2=s=1920x1080:r=60000/1001:d=20 -f lavfi -i $tone -t 20 -c:v libx264 -preset veryfast -c:a aac -shortest fps5994.mp4
T surround51;   ffmpeg $Q -f lavfi -i testsrc2=s=1280x720:r=24:d=20 -f lavfi -i "sine=frequency=330:sample_rate=48000,pan=5.1|FL=c0|FR=c0|FC=c0|LFE=c0|BL=c0|BR=c0" -t 20 -c:v libx264 -preset veryfast -c:a ac3 -shortest surround51.mkv
T ch8;          ffmpeg $Q -f lavfi -i testsrc2=s=1280x720:r=24:d=15 -f lavfi -i "sine=frequency=220:sample_rate=48000,pan=7.1|FL=c0|FR=c0|FC=c0|LFE=c0|BL=c0|BR=c0|SL=c0|SR=c0" -t 15 -c:v libx264 -preset veryfast -c:a aac -shortest ch8_71.mov
T wav24_10min;  ffmpeg $Q -f lavfi -i "sine=frequency=1000:sample_rate=48000" -t 600 -c:a pcm_s24le wav24_10min.wav
T flac96;       ffmpeg $Q -f lavfi -i "sine=frequency=2000:sample_rate=96000" -t 120 -c:a flac flac96k.flac
T opus_mono;    ffmpeg $Q -f lavfi -i "sine=frequency=500:sample_rate=48000" -t 90 -ac 1 -c:a libopus opus_mono.opus
T one_frame;    ffmpeg $Q -f lavfi -i testsrc2=s=1280x720:r=24 -frames:v 1 -c:v libx264 -an one_frame.mp4
T still_png;    ffmpeg $Q -f lavfi -i testsrc2=s=1920x1080 -frames:v 1 still.png
T unicode;      cp cam_1080_24.mp4 "ビデオ 01 (final) 🎬 ñ.mov"
T prores4k_big; ffmpeg $Q -f lavfi -i testsrc2=s=3840x2160:r=24:d=30 -f lavfi -i $tone -t 30 -c:v prores_ks -profile:v 3 -pix_fmt yuv422p10le -c:a pcm_s24le -shortest prores4k_big.mov
T long_3h;      ffmpeg $Q -f lavfi -i testsrc2=s=640x360:r=12:d=10800 -f lavfi -i $tone -t 10800 -c:v libx264 -preset ultrafast -crf 38 -g 120 -c:a aac -b:a 48k -shortest long_3h.mp4
T truncated;    head -c 1500000 cam_1080_24.mp4 > truncated.mp4
T not_media;    head -c 100000 /dev/urandom > not_media.mov
T GEN_DONE
