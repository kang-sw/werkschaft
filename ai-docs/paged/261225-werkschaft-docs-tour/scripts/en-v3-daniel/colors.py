from base import *
out=S/(name+'.mp4')
ff('-i',out,'-map','0','-c','copy','-video_track_timescale','30000','-movie_timescale','48000','-bsf:v','h264_metadata=colour_primaries=1:transfer_characteristics=1:matrix_coefficients=1:video_full_range_flag=0','-color_primaries','bt709','-color_trc','bt709','-colorspace','bt709','-movflags','+faststart','tagged.mp4')
for mode in ['a','v']:
 def dig(file):return ff('-i',file,'-map','0:'+mode,'-c','copy',*(['-bsf:v','filter_units=remove_types=7|8'] if mode=='v' else []),'-f','hash','-hash','sha256','-')
 assert dig(out)==dig('tagged.mp4'),mode
print('All picture and AAC payloads verified')
print(sp.check_output(['ffprobe','-v','error','-show_entries','stream=codec_name,duration,color_range,color_space,color_transfer,color_primaries:stream_disposition=default','-of','compact','tagged.mp4']).decode())

assert not Path('qa/unnamed.mp4').exists()
out.rename('qa/unnamed.mp4')
Path('tagged.mp4').replace(out)
