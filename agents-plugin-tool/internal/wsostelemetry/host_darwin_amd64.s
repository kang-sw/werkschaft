#include "textflag.h"
TEXT ·machTaskSelf(SB), NOSPLIT, $0-4
 MOVQ $telemetry_mach_task_self_(SB), AX
 MOVL (AX), AX
 MOVL AX, ret+0(FP)
 RET
