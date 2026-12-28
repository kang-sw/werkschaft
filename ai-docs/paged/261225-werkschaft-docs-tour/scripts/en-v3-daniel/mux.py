from master import *
out=S/(name+'.mp4')
ff('-itsoffset','-0.021333333333','-i','joined.aac','-map','0:a','-c','copy','-bsf:a','aac_adtstoasc','-movie_timescale','48000','final.m4a')
if not Path('qa/fast-first.mp4').exists():out.rename('qa/fast-first.mp4')
ff('-f','concat','-auto_convert','0','-safe','1','-i','chapters.txt','-i','final.m4a','-i',S/'werkschaft-tour-en-en.srt','-i',S/'werkschaft-tour-en-ko.srt','-map','0:v','-map','1:a','-map','2:s','-map','3:s','-map_metadata','-1','-c:v','copy','-bsf:v','setts=pts=round(PTS/1000)*1000:dts=round(DTS/1000)*1000:duration=1000','-video_track_timescale','30000','-c:a','copy','-c:s','mov_text','-metadata:s:a:0','language=eng','-metadata:s:s:0','language=eng','-metadata:s:s:1','language=kor','-disposition:s:0','default','-disposition:s:1','0','-movie_timescale','48000','-movflags','+faststart',out)
print(sp.check_output(['ffprobe','-v','error','-show_entries','stream=codec_name,profile,pix_fmt,color_space,width,height,avg_frame_rate,nb_frames,bit_rate,channels,sample_rate,duration,start_time:stream_tags=language:stream_disposition=default','-of','compact',out]).decode())
print('mux ebu',ebu(out))
