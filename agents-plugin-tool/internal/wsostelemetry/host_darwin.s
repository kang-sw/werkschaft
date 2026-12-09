#include "textflag.h"

TEXT mach_host_self_trampoline<>(SB), NOSPLIT, $0-0
 JMP telemetry_mach_host_self(SB)
GLOBL ·machHostSelf(SB), RODATA, $8
DATA ·machHostSelf(SB)/8, $mach_host_self_trampoline<>(SB)

TEXT host_statistics_trampoline<>(SB), NOSPLIT, $0-0
 JMP telemetry_host_statistics(SB)
GLOBL ·machHostStatistics(SB), RODATA, $8
DATA ·machHostStatistics(SB)/8, $host_statistics_trampoline<>(SB)

TEXT host_statistics64_trampoline<>(SB), NOSPLIT, $0-0
 JMP telemetry_host_statistics64(SB)
GLOBL ·machHostStatistics64(SB), RODATA, $8
DATA ·machHostStatistics64(SB)/8, $host_statistics64_trampoline<>(SB)

TEXT mach_port_deallocate_trampoline<>(SB), NOSPLIT, $0-0
 JMP telemetry_mach_port_deallocate(SB)
GLOBL ·machPortDeallocate(SB), RODATA, $8
DATA ·machPortDeallocate(SB)/8, $mach_port_deallocate_trampoline<>(SB)
