#include "textflag.h"

TEXT wslock_sysctl_trampoline<>(SB), NOSPLIT, $0-0
	JMP wslock_libc_sysctl(SB)
GLOBL ·darwinProcSysctlAddr(SB), RODATA, $8
DATA ·darwinProcSysctlAddr(SB)/8, $wslock_sysctl_trampoline<>(SB)
