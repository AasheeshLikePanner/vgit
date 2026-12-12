// Optional macOS H.264 frame decoder for vgit. Requires VideoToolbox hardware
// acceleration and the FFmpeg development libraries. stdout is private to vgit.
#include <VideoToolbox/VideoToolbox.h>
#include <libavformat/avformat.h>
#include <libavutil/pixfmt.h>
#include <libavutil/parseutils.h>
#include <stdatomic.h>
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

typedef struct { CVPixelBufferRef frame; atomic_int error; CMTime wanted; } Target;
static void got_frame(void *opaque, void *source, OSStatus status, VTDecodeInfoFlags info,
                      CVImageBufferRef image, CMTime pts, CMTime duration) {
    Target *t = opaque;
    if (status) atomic_store(&t->error, status);
    if (image && source && CMTimeCompare(pts, t->wanted) == 0) t->frame = CVPixelBufferRetain(image);
}

static int make_description(AVCodecParameters *par, CMVideoFormatDescriptionRef *format) {
    const unsigned char *bytes = par->extradata;
    if (par->extradata_size < 7 || bytes[0] != 1) return 1;
    size_t length = (size_t)par->extradata_size;
    const uint8_t *data[31+255];
    size_t sizes[31+255], n = 0;
    size_t p = 6;
    unsigned count = bytes[5] & 31;
    for (int group = 0; group < 2; group++) {
        for (unsigned i = 0; i < count; ++i) {
            if (p+2 > length) return 1;
            size_t sz = (bytes[p] << 8) | bytes[p+1];
            p += 2;
            if (sz == 0 || p+sz > length) return 1;
            data[n] = bytes+p; sizes[n++] = sz; p += sz;
        }
        if (group == 0) {
            if (p >= length) return 1;
            count = bytes[p++];
        }
    }
    return CMVideoFormatDescriptionCreateFromH264ParameterSets(NULL,n,data,sizes,(bytes[4]&3)+1,format);
}

static int emit(const Target *t, const AVCodecParameters *par) {
    if (!t->frame || atomic_load(&t->error) || CVPixelBufferGetPlaneCount(t->frame) != 2) return 1;
    const size_t width = CVPixelBufferGetWidthOfPlane(t->frame, 0);
    const size_t height = CVPixelBufferGetHeightOfPlane(t->frame, 0);
    if (width != (size_t)par->width || height != (size_t)par->height ||
        CVPixelBufferGetWidthOfPlane(t->frame,1)*2 != width ||
        CVPixelBufferGetHeightOfPlane(t->frame,1)*2 != height) return 1;
    uint8_t *row = malloc(width/2);
    if (!row) return 1;
    if (CVPixelBufferLockBaseAddress(t->frame, kCVPixelBufferLock_ReadOnly)) {
        free(row);
        return 1;
    }

    // Keep swscale on the existing FFmpeg path. Only the selected hardware
    // surface crosses into CPU memory, in the same planar format as software.
    int failed = printf("vgit-h264-v1 %zu %zu\n", width, height) < 0;
    const uint8_t *luma = CVPixelBufferGetBaseAddressOfPlane(t->frame,0);
    const uint8_t *chroma = CVPixelBufferGetBaseAddressOfPlane(t->frame,1);
    const size_t ypitch = CVPixelBufferGetBytesPerRowOfPlane(t->frame,0);
    const size_t cpitch = CVPixelBufferGetBytesPerRowOfPlane(t->frame,1);
    for (size_t y = 0; !failed && y < height; y++)
        failed = fwrite(luma + y*ypitch,1,width,stdout) != width;
    for (size_t c = 0; c < 2; c++) {
        for (size_t y = 0; !failed && y < height/2; y++) {
            for (size_t x = 0; x < width/2; x++) row[x] = chroma[y*cpitch + 2*x + c];
            failed = fwrite(row,1,width/2,stdout) != width/2;
        }
    }
    CVPixelBufferUnlockBaseAddress(t->frame,kCVPixelBufferLock_ReadOnly);
    free(row);
    return failed || fflush(stdout) != 0;
}

int main(int argc, char **argv) {
    if (argc != 3) return 2;
    int64_t seek_us = 0;
    if (av_parse_time(&seek_us, argv[2], 1) < 0 || seek_us < 0) return 2;
    AVFormatContext *in = NULL;
    if (avformat_open_input(&in, argv[1], NULL, NULL) < 0) return 3;
    int vs = -1;
    for (unsigned i = 0; i < in->nb_streams; i++) {
        if (in->streams[i]->codecpar->codec_type == AVMEDIA_TYPE_VIDEO) { vs = i; break; }
    }
    if (vs < 0) return 4;
    AVStream *s = in->streams[vs];
    AVCodecParameters *par = s->codecpar;
    if (par->codec_id != AV_CODEC_ID_H264 || par->codec_tag != MKTAG('a','v','c','1') ||
        par->width < 2 || par->height < 2 ||
        (par->width & 1) || (par->height & 1) || !par->extradata ||
        (par->format != AV_PIX_FMT_NONE && par->format != AV_PIX_FMT_YUV420P && par->format != AV_PIX_FMT_YUVJ420P)) return 4;
    AVRational timebase = s->time_base;
    AVRational rate = s->avg_frame_rate;
    if ((in->start_time != 0 && (in->nb_streams != 1 || in->start_time != AV_NOPTS_VALUE)) ||
        s->start_time != 0 || rate.num <= 0 || rate.den <= 0 ||
        timebase.num != 1 || timebase.den <= 0) return 4;
    // Match FFmpeg's seek threshold on the stream's integer timestamp grid.
    // Between-frame seeks go through FFmpeg so its normal rounding applies.
    AVRational period = av_inv_q(rate);
    int64_t step = av_rescale_q(1, period, timebase);
    if (step <= 0 || step > INT64_MAX/16 || av_compare_ts(step, timebase, 1, period)) return 4;
    int64_t want = av_rescale_q(seek_us, AV_TIME_BASE_Q, timebase);
    if (want < 0 || want > INT64_MAX-16*step || want % step || av_seek_frame(in, vs, want, AVSEEK_FLAG_BACKWARD) < 0) return 5;
    CMVideoFormatDescriptionRef format=NULL;
    if (make_description(par,&format)) return 6;
    const void *reqkey=kVTVideoDecoderSpecification_RequireHardwareAcceleratedVideoDecoder;
    const void *reqval=kCFBooleanTrue;
    CFDictionaryRef req=CFDictionaryCreate(NULL,&reqkey,&reqval,1,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
    const void *pixkey=kCVPixelBufferPixelFormatTypeKey;
    int pixel=kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange;
    CFNumberRef pixval=CFNumberCreate(NULL,kCFNumberIntType,&pixel);
    CFDictionaryRef pix=CFDictionaryCreate(NULL,&pixkey,(const void **)&pixval,1,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
    VTDecompressionSessionRef session=NULL;
    Target target={.wanted = CMTimeMake(want*timebase.num,timebase.den)};
    VTDecompressionOutputCallbackRecord cb={got_frame,&target};
    OSStatus status=VTDecompressionSessionCreate(NULL,format,req,pix,&cb,&session);
    if (status) { fprintf(stderr,"create VideoToolbox session: %d\n",status); return 7; }
    AVPacket *pkt=av_packet_alloc();
    if (!pkt) return 8;
    int submitted=0, packets=0;
    while (av_read_frame(in,pkt)>=0) {
        if (pkt->stream_index != vs) { av_packet_unref(pkt); continue; }
        if (pkt->size <= 0 || pkt->pts == AV_NOPTS_VALUE || pkt->dts == AV_NOPTS_VALUE ||
            (pkt->flags & AV_PKT_FLAG_CORRUPT) || (packets == 0 && !(pkt->flags & AV_PKT_FLAG_KEY))) return 8;
        if (pkt->dts > want + 16*step || ++packets > 4096) break;
        CMBlockBufferRef block=NULL;
        CMSampleBufferRef sample=NULL;
        size_t size=(size_t)pkt->size;
        status=CMBlockBufferCreateWithMemoryBlock(NULL,NULL,size,NULL,NULL,0,size,kCMBlockBufferAssureMemoryNowFlag,&block);
        if (!status) status=CMBlockBufferReplaceDataBytes(pkt->data,block,0,size);
        CMSampleTimingInfo timing={
            CMTimeMake(pkt->duration*timebase.num,timebase.den),
            CMTimeMake(pkt->pts*timebase.num,timebase.den),
            pkt->dts == AV_NOPTS_VALUE ? kCMTimeInvalid : CMTimeMake(pkt->dts*timebase.num,timebase.den)
        };
        if (!status) status=CMSampleBufferCreateReady(NULL,block,format,1,1,&timing,1,&size,&sample);
        int selected=pkt->pts==want;
        if (!status) status=VTDecompressionSessionDecodeFrame(session,sample,kVTDecodeFrame_EnableAsynchronousDecompression|(selected ? 0 : kVTDecodeFrame_DoNotOutputFrame),selected ? &target : NULL,NULL);
        if (sample) CFRelease(sample);
        if (block) CFRelease(block);
        av_packet_unref(pkt);
        if (status) { fprintf(stderr,"decode %d\n",status); return 9; }
        if (selected) { submitted=1; break; }
    }
    VTDecompressionSessionFinishDelayedFrames(session);
    VTDecompressionSessionWaitForAsynchronousFrames(session);
    if (!submitted || emit(&target, par)) { fprintf(stderr,"no exact target %" PRId64 " err=%d\n",want,atomic_load(&target.error)); return 10; }
    VTDecompressionSessionInvalidate(session);
    CVPixelBufferRelease(target.frame);
    CFRelease(session); CFRelease(req); CFRelease(pix); CFRelease(pixval); CFRelease(format);
    av_packet_free(&pkt);
    avformat_close_input(&in);
    return 0;
}
