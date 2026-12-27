package repository

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/scenario-test-framework/stfw/internal/domain/run"
)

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

func TestListRunIDsOrder(t *testing.T) {
	t.Run("ListRunIDs_同一採番時刻でpidの桁数が異なる場合_pidの数値順であること", func(t *testing.T) {
		// Arrange
		// CI で発生した組み合わせ。文字列順では 9855 が 10006 より後になる
		projDir := t.TempDir()
		for _, id := range []string{"_20261117235333_10006", "_20261117235334_7", "_20261117235333_9855"} {
			writeStartedJournal(t, projDir, id)
		}
		// Act
		ids, err := ListRunIDs(projDir)
		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"_20261117235333_9855", "_20261117235333_10006", "_20261117235334_7"}
		if !reflect.DeepEqual(ids, want) {
			t.Errorf("ListRunIDs() = %v, want %v", ids, want)
		}
	})

	t.Run("LatestRunID_同一採番時刻でpidの桁数が異なる場合_pidの数値が大きい方であること", func(t *testing.T) {
		// Arrange
		projDir := t.TempDir()
		for _, id := range []string{"_20261117235333_9855", "_20261117235333_10006"} {
			writeStartedJournal(t, projDir, id)
		}
		// Act
		latest, err := LatestRunID(projDir)
		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if latest != "_20261117235333_10006" {
			t.Errorf("LatestRunID() = %s, want _20261117235333_10006", latest)
		}
	})
}

func TestInitializingRuns(t *testing.T) {
	t.Run("ListRunIDs_初期化中の場合_実行履歴に含めず期限切れで削除すること", func(t *testing.T) {
		// Arrange
		projDir := t.TempDir()
		ts := time.Date(2026, 7, 23, 12, 0, 0, 0, time.Local)
		id := run.NewRunID(ts, 1)
		j, err := CreateJournal(projDir, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := j.Close(); err != nil {
			t.Fatal(err)
		}

		// Act
		ids, listErr := ListRunIDs(projDir)
		deleted, err := HousekeepRuns(projDir, ReportsDir(projDir), ts.Add(time.Second))

		// Assert
		if listErr != nil || len(ids) != 0 {
			t.Errorf("ListRunIDs() = %v, %v, want no runs", ids, listErr)
		}
		if err != nil || !reflect.DeepEqual(deleted, []string{id.String()}) {
			t.Errorf("HousekeepRuns() = %v, %v, want [%s]", deleted, err, id)
		}
		if _, err := os.Stat(RunDir(projDir, id.String())); !os.IsNotExist(err) {
			t.Errorf("run directory still exists or stat failed: %v", err)
		}
	})
}
