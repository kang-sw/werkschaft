#include "textflag.h"

TEXT proc_pid_rusage_trampoline<>(SB), NOSPLIT, $0-0
 JMP cpubudget_proc_pid_rusage(SB)
GLOBL ·groupProcPIDRusage(SB), RODATA, $8
DATA ·groupProcPIDRusage(SB)/8, $proc_pid_rusage_trampoline<>(SB)

TEXT mach_timebase_info_trampoline<>(SB), NOSPLIT, $0-0
 JMP cpubudget_mach_timebase_info(SB)
GLOBL ·groupMachTimebaseInfo(SB), RODATA, $8
DATA ·groupMachTimebaseInfo(SB)/8, $mach_timebase_info_trampoline<>(SB)
