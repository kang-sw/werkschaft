#include "textflag.h"
TEXT ·machTaskSelf(SB), NOSPLIT, $0-4
 MOVD $telemetry_mach_task_self_(SB), R0
 MOVWU (R0), R0
 MOVW R0, ret+0(FP)
 RET
