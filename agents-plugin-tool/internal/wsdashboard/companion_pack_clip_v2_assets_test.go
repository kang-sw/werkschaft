package wsdashboard

import (
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"testing"
)

func TestCompanionClipV2BundledAssets(t *testing.T) {
	want := []string{
		"std:fx/breath-calm",
		"std:fx/headshake",
		"std:fx/nod",
		"std:hand/fist",
		"std:hand/open",
		"std:hand/peace",
		"std:hand/phone-grip",
		"std:hand/point",
		"std:motion/cheer",
		"std:motion/coffee",
		"std:motion/dangle",
		"std:motion/headrub",
		"std:motion/laptop_work",
		"std:motion/nod",
		"std:motion/phone_check",
		"std:motion/point",
		"std:motion/shake",
		"std:motion/wave",
		"std:pose/idle-relaxed",
	}
	for _, key := range companionSentinelKeys {
		ref := "std:motion/" + key
		if !slices.Contains(want, ref) {
			want = append(want, ref)
		}
	}
	sort.Strings(want)
	std := companionClipV2Std()
	if got := sortedCompanionKeys(std); !slices.Equal(got, want) {
		t.Fatalf("embedded index keys = %v, want %v", got, want)
	}
	for _, ref := range want {
		t.Run(ref, func(t *testing.T) {
			// References use the embedded filename; clip headers use pack-safe keys.
			key := strings.ReplaceAll(path.Base(ref), "-", "_")
			checked, err := validateCompanionClipV2(std[ref], key)
			if err != nil {
				t.Fatal(err)
			}
			if len(checked.Warnings) != 0 {
				t.Fatalf("legacy fixture warnings = %q", checked.Warnings)
			}
			_, err = walkCompanionClipV2(ref, func(child string) (companionClipV2Source, error) {
				return resolveCompanionClipV2(child, func(string) bool { return false }, std, func(string) ([]byte, error) {
					return nil, os.ErrNotExist
				})
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
