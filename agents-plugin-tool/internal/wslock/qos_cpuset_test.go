package wslock

import (
	"encoding/binary"
	"strings"
	"testing"
)

func encodeCpuSetEntry(size uint32, recType uint32, group uint16, lp, eff uint8) []byte {
	rec := make([]byte, size)
	binary.LittleEndian.PutUint32(rec[0:4], size)
	binary.LittleEndian.PutUint32(rec[4:8], recType)
	if recType == cpuSetTypeCPU && size >= cpuSetEntryMinSize {
		binary.LittleEndian.PutUint16(rec[12:14], group)
		rec[14] = lp
		rec[18] = eff
	}
	return rec
}

func TestPCoreCpuSetParser(t *testing.T) {
	t.Run("hybrid_intel_p_and_e_cores", func(t *testing.T) {
		var buf []byte
		// 12 P-core logical processors (LP 0..11, eff=1) + 4 E-cores (LP 12..15, eff=0).
		for lp := uint8(0); lp < 12; lp++ {
			buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, lp, 1)...)
		}
		for lp := uint8(12); lp < 16; lp++ {
			buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, lp, 0)...)
		}
		mask, hybrid, reason := parsePCoreCpuSetBuffer(buf)
		if mask != 0x0FFF || !hybrid || reason != "" {
			t.Fatalf("got (0x%x, %v, %q), want (0xfff, true, \"\")", mask, hybrid, reason)
		}
	})

	t.Run("hybrid_three_tier_selects_highest_class", func(t *testing.T) {
		var buf []byte
		// Interleave a non-CpuSet record (type=1) to verify skipping works.
		buf = append(buf, encodeCpuSetEntry(16, 1, 0, 0, 0)...)
		for lp := uint8(0); lp < 4; lp++ {
			buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, lp, 2)...)
		}
		for lp := uint8(4); lp < 8; lp++ {
			buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, lp, 1)...)
		}
		for lp := uint8(8); lp < 10; lp++ {
			buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, lp, 0)...)
		}
		mask, hybrid, reason := parsePCoreCpuSetBuffer(buf)
		if mask != 0x000F || !hybrid || reason != "" {
			t.Fatalf("got (0x%x, %v, %q), want (0xf, true, \"\")", mask, hybrid, reason)
		}
	})

	t.Run("hybrid_high_bit_indices_up_to_63", func(t *testing.T) {
		var buf []byte
		buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, 0, 0)...)
		buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, 62, 1)...)
		buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, 63, 1)...)
		want := (uint64(1) << 62) | (uint64(1) << 63)
		mask, hybrid, reason := parsePCoreCpuSetBuffer(buf)
		if mask != want || !hybrid || reason != "" {
			t.Fatalf("got (0x%x, %v, %q), want (0x%x, true, \"\")", mask, hybrid, reason, want)
		}
	})

	t.Run("sixty_four_logical_processors_fail_open", func(t *testing.T) {
		var buf []byte
		for lp := uint8(0); lp < 64; lp++ {
			buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, lp, lp%2)...)
		}
		mask, hybrid, reason := parsePCoreCpuSetBuffer(buf)
		if mask != 0 || hybrid || !strings.Contains(reason, "64") {
			t.Fatalf("got (0x%x, %v, %q), want fail-open 64-CPU reason", mask, hybrid, reason)
		}
	})

	t.Run("homogeneous_cpu_is_silent", func(t *testing.T) {
		var buf []byte
		for lp := uint8(0); lp < 8; lp++ {
			buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, lp, 0)...)
		}
		mask, hybrid, reason := parsePCoreCpuSetBuffer(buf)
		if mask != 0 || hybrid || reason != "" {
			t.Fatalf("got (0x%x, %v, %q), want (0, false, \"\")", mask, hybrid, reason)
		}
	})

	t.Run("multi_group_fails_open", func(t *testing.T) {
		var buf []byte
		buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, 0, 1)...)
		buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 1, 0, 0)...)
		mask, hybrid, reason := parsePCoreCpuSetBuffer(buf)
		if mask != 0 || hybrid || !strings.Contains(reason, "multi-group") {
			t.Fatalf("got (0x%x, %v, %q), want fail-open multi-group reason", mask, hybrid, reason)
		}
	})

	t.Run("logical_processor_64_or_more_fails_open", func(t *testing.T) {
		var buf []byte
		buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, 0, 1)...)
		buf = append(buf, encodeCpuSetEntry(32, cpuSetTypeCPU, 0, 64, 0)...)
		mask, hybrid, reason := parsePCoreCpuSetBuffer(buf)
		if mask != 0 || hybrid || !strings.Contains(reason, "64") {
			t.Fatalf("got (0x%x, %v, %q), want fail-open >=64 reason", mask, hybrid, reason)
		}
	})

	for _, tc := range []struct {
		name string
		buf  []byte
	}{
		{"empty", nil},
		{"truncated_header", []byte{1, 2, 3, 4}},
		{"zero_size", make([]byte, 32)},
		{"size_smaller_than_header", func() []byte {
			b := make([]byte, 32)
			binary.LittleEndian.PutUint32(b[0:4], 4)
			return b
		}()},
		{"size_exceeds_buffer", func() []byte {
			b := make([]byte, 24)
			binary.LittleEndian.PutUint32(b[0:4], 64)
			return b
		}()},
		{"size_uint32_max", func() []byte {
			b := make([]byte, 32)
			binary.LittleEndian.PutUint32(b[0:4], 0xFFFFFFFF)
			return b
		}()},
		{"truncated_cpuset_entry", func() []byte {
			b := make([]byte, 16)
			binary.LittleEndian.PutUint32(b[0:4], 16)
			binary.LittleEndian.PutUint32(b[4:8], cpuSetTypeCPU)
			return b
		}()},
		{"no_cpuset_entries", encodeCpuSetEntry(16, 2, 0, 0, 0)},
	} {
		t.Run("malformed_"+tc.name, func(t *testing.T) {
			mask, hybrid, reason := parsePCoreCpuSetBuffer(tc.buf)
			if mask != 0 || hybrid || reason == "" {
				t.Fatalf("got (0x%x, %v, %q), want (0, false, non-empty reason)", mask, hybrid, reason)
			}
		})
	}
}
