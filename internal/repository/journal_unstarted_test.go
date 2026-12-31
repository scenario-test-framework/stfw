package repository

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/scenario-test-framework/stfw/internal/domain/run"
)

// writeStartedJournal は最初のイベント (run の node_start) まで記録した run を作る。
func writeStartedJournal(t *testing.T, projDir, id string) {
	t.Helper()
	runID, err := run.ParseRunID(id)
	if err != nil {
		t.Fatal(err)
	}
	j, err := CreateJournal(projDir, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = j.Close() }()
	if err := j.Append(run.NewNodeStartEvent(time.Now(), run.NewRunNodeID(runID), run.NodeTypeRun, nil)); err != nil {
		t.Fatal(err)
	}
}

// TestIsUnstartedRun は未開始の run の判定 (AS-BUILT §5.5) を固定する。
func TestIsUnstartedRun(t *testing.T) {
	const id = "_20260723120000_1"

	t.Run("IsUnstartedRun_ジャーナルが0バイトの場合_未開始であること", func(t *testing.T) {
		// Arrange
		projDir := t.TempDir()
		if err := os.MkdirAll(RunDir(projDir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(JournalPath(projDir, id), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		// Act
		got := IsUnstartedRun(projDir, id)
		// Assert
		if !got {
			t.Error("IsUnstartedRun() = false, want true")
		}
	})

	t.Run("IsUnstartedRun_ジャーナルが未作成の場合_未開始であること", func(t *testing.T) {
		// Arrange
		projDir := t.TempDir()
		if err := os.MkdirAll(RunDir(projDir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		// Act
		got := IsUnstartedRun(projDir, id)
		// Assert
		if !got {
			t.Error("IsUnstartedRun() = false, want true")
		}
	})

	t.Run("IsUnstartedRun_イベントが記録済みの場合_未開始でないこと", func(t *testing.T) {
		// Arrange
		projDir := t.TempDir()
		writeStartedJournal(t, projDir, id)
		// Act
		got := IsUnstartedRun(projDir, id)
		// Assert
		if got {
			t.Error("IsUnstartedRun() = true, want false")
		}
	})

	t.Run("IsUnstartedRun_runディレクトリが無い場合_未開始でないこと", func(t *testing.T) {
		// Arrange
		// 存在しない run_id の明示指定を未開始と取り違えない
		projDir := t.TempDir()
		// Act
		got := IsUnstartedRun(projDir, id)
		// Assert
		if got {
			t.Error("IsUnstartedRun() = true, want false")
		}
	})

	t.Run("IsUnstartedRun_ジャーナルがディレクトリの場合_未開始でないこと", func(t *testing.T) {
		// Arrange
		// 読み込みの失敗を未開始として隠さない
		projDir := t.TempDir()
		if err := os.MkdirAll(JournalPath(projDir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		// Act
		got := IsUnstartedRun(projDir, id)
		// Assert
		if got {
			t.Error("IsUnstartedRun() = true, want false")
		}
	})

	t.Run("IsUnstartedRun_ジャーナルが参照切れのシンボリックリンクの場合_未開始でないこと", func(t *testing.T) {
		// Arrange
		// リンク先が一時的に見えないだけの run を、未作成と取り違えない
		projDir := t.TempDir()
		if err := os.MkdirAll(RunDir(projDir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(projDir, "missing"), JournalPath(projDir, id)); err != nil {
			t.Skipf("symlink is not available: %v", err)
		}
		// Act
		got := IsUnstartedRun(projDir, id)
		// Assert
		if got {
			t.Error("IsUnstartedRun() = true, want false")
		}
	})
}
