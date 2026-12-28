#include "textflag.h"

TEXT ·taskSelfPort(SB), NOSPLIT, $0-4
 MOVQ $tasks_mach_task_self_(SB), AX
 MOVL (AX), AX
 MOVL AX, ret+0(FP)
 RET
