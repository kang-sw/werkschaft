#include "textflag.h"

TEXT proc_pid_rusage_trampoline<>(SB), NOSPLIT, $0-0
 JMP telemetry_proc_pid_rusage(SB)
GLOBL ·selfProcPIDRusage(SB), RODATA, $8
DATA ·selfProcPIDRusage(SB)/8, $proc_pid_rusage_trampoline<>(SB)

TEXT mach_timebase_info_trampoline<>(SB), NOSPLIT, $0-0
 JMP telemetry_mach_timebase_info(SB)
GLOBL ·selfMachTimebaseInfo(SB), RODATA, $8
DATA ·selfMachTimebaseInfo(SB)/8, $mach_timebase_info_trampoline<>(SB)
