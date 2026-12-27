#include "textflag.h"

TEXT mach_host_self_trampoline<>(SB), NOSPLIT, $0-0
 JMP tasks_mach_host_self(SB)
GLOBL ·taskMachHostSelf(SB), RODATA, $8
DATA ·taskMachHostSelf(SB)/8, $mach_host_self_trampoline<>(SB)

TEXT mach_port_deallocate_trampoline<>(SB), NOSPLIT, $0-0
 JMP tasks_mach_port_deallocate(SB)
GLOBL ·taskMachPortDeallocate(SB), RODATA, $8
DATA ·taskMachPortDeallocate(SB)/8, $mach_port_deallocate_trampoline<>(SB)

TEXT host_processor_info_trampoline<>(SB), NOSPLIT, $0-0
 JMP tasks_host_processor_info(SB)
GLOBL ·taskHostProcessorInfo(SB), RODATA, $8
DATA ·taskHostProcessorInfo(SB)/8, $host_processor_info_trampoline<>(SB)

TEXT vm_deallocate_trampoline<>(SB), NOSPLIT, $0-0
 JMP tasks_vm_deallocate(SB)
GLOBL ·taskVMDeallocate(SB), RODATA, $8
DATA ·taskVMDeallocate(SB)/8, $vm_deallocate_trampoline<>(SB)

TEXT proc_pid_rusage_trampoline<>(SB), NOSPLIT, $0-0
 JMP tasks_proc_pid_rusage(SB)
GLOBL ·taskProcPIDRusage(SB), RODATA, $8
DATA ·taskProcPIDRusage(SB)/8, $proc_pid_rusage_trampoline<>(SB)

TEXT proc_pidinfo_trampoline<>(SB), NOSPLIT, $0-0
 JMP tasks_proc_pidinfo(SB)
GLOBL ·taskProcPIDInfo(SB), RODATA, $8
DATA ·taskProcPIDInfo(SB)/8, $proc_pidinfo_trampoline<>(SB)
