package diffutil

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/livereview/pkg/models"
)

func TestPackageModelDiffsToZipBase64_Roundtrip(t *testing.T) {
	diffs := []*models.CodeDiff{
		{
			FilePath:    "main.go",
			OldFilePath: "main.go",
			NewContent:  "package main\n\nfunc main() {}\n",
			Hunks: []models.DiffHunk{
				{
					OldStartLine: 1,
					OldLineCount: 1,
					NewStartLine: 1,
					NewLineCount: 3,
					Content:      "@@ -1,1 +1,3 @@\n package main\n+\n+func main() {}",
				},
			},
		},
		{
			FilePath: "new_file.py",
			IsNew:    true,
			Hunks: []models.DiffHunk{
				{
					OldStartLine: 0,
					OldLineCount: 0,
					NewStartLine: 1,
					NewLineCount: 2,
					Content:      "@@ -0,0 +1,2 @@\n+import os\n+print('hello')",
				},
			},
		},
	}

	extras := map[string][]byte{
		".lrc/policy/tools.toml": []byte("[ruff]\nenabled = true\n"),
	}

	encoded, err := PackageModelDiffsToZipBase64WithExtras(diffs, extras)
	if err != nil {
		t.Fatalf("PackageModelDiffsToZipBase64WithExtras failed: %v", err)
	}
	if encoded == "" {
		t.Fatalf("expected non-empty base64 string")
	}

	localDiffs, bundle, err := ParseDiffZipBase64(encoded)
	if err != nil {
		t.Fatalf("ParseDiffZipBase64 failed on generated zip: %v", err)
	}

	if len(localDiffs) != 2 {
		t.Fatalf("expected 2 local diffs, got %d", len(localDiffs))
	}

	if localDiffs[0].NewPath != "main.go" {
		t.Errorf("expected first diff to be main.go, got %s", localDiffs[0].NewPath)
	}

	if localDiffs[1].NewPath != "new_file.py" {
		t.Errorf("expected second diff to be new_file.py, got %s", localDiffs[1].NewPath)
	}

	if toolsToml, ok := bundle.Files["policy/tools.toml"]; !ok || !strings.Contains(string(toolsToml), "ruff") {
		t.Errorf("expected .lrc bundle to contain policy/tools.toml with ruff, got %v", bundle.Files)
	}
}

func TestParseDiffZipBase64_PreservesPolicyModTime(t *testing.T) {
	wantTime := time.Date(2026, 11, 29, 12, 30, 0, 0, time.UTC)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	diffHdr := &zip.FileHeader{Name: "changes.diff", Method: zip.Deflate, Modified: wantTime}
	diffW, err := zw.CreateHeader(diffHdr)
	if err != nil {
		t.Fatalf("CreateHeader diff: %v", err)
	}
	_, _ = diffW.Write([]byte("diff --git a/app.py b/app.py\n--- a/app.py\n+++ b/app.py\n@@ -1,1 +1,1 @@\n-x = 1\n+x = 2\n"))

	policyHdr := &zip.FileHeader{Name: ".lrc/policy/tools.toml", Method: zip.Deflate, Modified: wantTime}
	policyW, err := zw.CreateHeader(policyHdr)
	if err != nil {
		t.Fatalf("CreateHeader policy: %v", err)
	}
	_, _ = policyW.Write([]byte("[ruff]\nenabled = true\n"))

	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	_, bundle, err := ParseDiffZipBase64(base64.StdEncoding.EncodeToString(buf.Bytes()))
	if err != nil {
		t.Fatalf("ParseDiffZipBase64 failed: %v", err)
	}
	if bundle.PolicyUpdatedAt.IsZero() {
		t.Fatalf("expected non-zero PolicyUpdatedAt preserved from zip entry")
	}
	if diff := bundle.PolicyUpdatedAt.Sub(wantTime); diff < -2*time.Second || diff > 2*time.Second {
		t.Fatalf("expected PolicyUpdatedAt close to %v, got %v", wantTime, bundle.PolicyUpdatedAt)
	}
}

func TestParseDiffZipBase64_ZeroZipModTimeLeavesPolicyUpdatedAtZero(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	diffW, err := zw.Create("changes.diff")
	if err != nil {
		t.Fatalf("Create diff: %v", err)
	}
	_, _ = diffW.Write([]byte("diff --git a/app.py b/app.py\n--- a/app.py\n+++ b/app.py\n@@ -1,1 +1,1 @@\n-x = 1\n+x = 2\n"))

	policyW, err := zw.Create(".lrc/policy/tools.toml")
	if err != nil {
		t.Fatalf("Create policy: %v", err)
	}
	_, _ = policyW.Write([]byte("[ruff]\nenabled = true\n"))

	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	_, bundle, err := ParseDiffZipBase64(base64.StdEncoding.EncodeToString(buf.Bytes()))
	if err != nil {
		t.Fatalf("ParseDiffZipBase64 failed: %v", err)
	}
	if !bundle.PolicyUpdatedAt.IsZero() {
		t.Fatalf("expected zero PolicyUpdatedAt when zip header omits mtime (must not read extraction time), got %v", bundle.PolicyUpdatedAt)
	}
}

func TestConvertModelDiffsToLocal(t *testing.T) {
	diffs := []*models.CodeDiff{
		{
			FilePath:    "pkg/service.go",
			OldFilePath: "pkg/service.go",
			Hunks: []models.DiffHunk{
				{
					OldStartLine: 10,
					OldLineCount: 2,
					NewStartLine: 10,
					NewLineCount: 3,
					Content:      "@@ -10,2 +10,3 @@\n func Foo() {\n-bar()\n+baz()\n }",
				},
			},
		},
	}

	locals := ConvertModelDiffsToLocal(diffs)
	if len(locals) != 1 {
		t.Fatalf("expected 1 local diff, got %d", len(locals))
	}

	if locals[0].NewPath != "pkg/service.go" {
		t.Errorf("expected new path pkg/service.go, got %s", locals[0].NewPath)
	}

	if len(locals[0].Hunks) != 1 {
		t.Fatalf("expected 1 hunk, got %d", len(locals[0].Hunks))
	}

	hunk := locals[0].Hunks[0]
	if hunk.OldStartLine != 10 || hunk.NewStartLine != 10 {
		t.Errorf("unexpected hunk line numbers: %+v", hunk)
	}

	if len(hunk.Lines) != 4 {
		t.Errorf("expected 4 lines in hunk, got %d", len(hunk.Lines))
	}
}

func TestConvertModelDiffsToLocal_BlankLines(t *testing.T) {
	diffs := []*models.CodeDiff{
		{
			FilePath:    "pkg/service.go",
			OldFilePath: "pkg/service.go",
			Hunks: []models.DiffHunk{
				{
					OldStartLine: 1,
					OldLineCount: 3,
					NewStartLine: 1,
					NewLineCount: 3,
					Content:      "@@ -1,3 +1,3 @@\n line1\n \n line3\n",
				},
				{
					OldStartLine: 10,
					OldLineCount: 2,
					NewStartLine: 10,
					NewLineCount: 2,
					Content:      "@@ -10,2 +10,2 @@\n line10\n\n",
				},
			},
		},
	}

	locals := ConvertModelDiffsToLocal(diffs)
	if len(locals) != 1 || len(locals[0].Hunks) != 2 {
		t.Fatalf("expected 1 local diff with 2 hunks, got %d", len(locals))
	}
	hunk1 := locals[0].Hunks[0]
	if len(hunk1.Lines) != 3 {
		t.Errorf("expected 3 lines in hunk1, got %d", len(hunk1.Lines))
	}
	if hunk1.Lines[1].Content != "" || hunk1.Lines[1].LineType != "context" {
		t.Errorf("expected empty context line, got %+v", hunk1.Lines[1])
	}
	hunk2 := locals[0].Hunks[1]
	if len(hunk2.Lines) != 2 {
		t.Errorf("expected 2 lines in hunk2, got %d", len(hunk2.Lines))
	}
	if hunk2.Lines[1].Content != "" || hunk2.Lines[1].LineType != "context" {
		t.Errorf("expected empty context line without space prefix, got %+v", hunk2.Lines[1])
	}
}

func TestBuildUnifiedDiffFromModelDiffs_HunkHeaderSynthesizing(t *testing.T) {
	// Tests both hunks with pre-existing @@ headers and hunks without (requiring synthesized header)
	diffs := []*models.CodeDiff{
		{
			FilePath:    "test.txt",
			OldFilePath: "test.txt",
			Hunks: []models.DiffHunk{
				{
					OldStartLine: 1,
					OldLineCount: 1,
					NewStartLine: 1,
					NewLineCount: 2,
					Content:      " line1\n+line2\n", // No @@ prefix
				},
				{
					OldStartLine: 10,
					OldLineCount: 1,
					NewStartLine: 10,
					NewLineCount: 1,
					Content:      "@@ -10,1 +10,1 @@\n-old\n+new\n", // Has @@ prefix
				},
			},
		},
	}

	unified := BuildUnifiedDiffFromModelDiffs(diffs)
	if !strings.Contains(unified, "@@ -1,1 +1,2 @@") {
		t.Errorf("expected synthesized header for hunk without @@, got: %s", unified)
	}
	if !strings.Contains(unified, "@@ -10,1 +10,1 @@") {
		t.Errorf("expected preserved header for hunk with @@, got: %s", unified)
	}
	// Verify no double @@ in output
	if strings.Contains(unified, "@@\n@@") {
		t.Errorf("found duplicate @@ headers: %s", unified)
	}
}

func TestPackageModelDiffsToZipBase64_DiffOnlyOmitsPartialFileFragments(t *testing.T) {
	diffs := []*models.CodeDiff{
		{
			FilePath:    "pkg/service.go",
			OldFilePath: "pkg/service.go",
			Hunks: []models.DiffHunk{
				{
					OldStartLine: 16,
					OldLineCount: 3,
					NewStartLine: 16,
					NewLineCount: 4,
					Content:      "@@ -16,3 +16,4 @@\n func Run() {\n+\tcheck()\n }\n",
				},
			},
		},
	}

	encoded, err := PackageModelDiffsToZipBase64(diffs)
	if err != nil {
		t.Fatalf("PackageModelDiffsToZipBase64 failed: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "diff.txt" {
		names := make([]string, len(zr.File))
		for i, f := range zr.File {
			names[i] = f.Name
		}
		t.Fatalf("expected zip to contain only diff.txt in diff-only mode, got %v", names)
	}
}

