package handlers

import (
	"testing"

	"github.com/konzani/buildflow/internal/db"
)

func TestValidateTrackerTaskRequest(t *testing.T) {
	request := trackerTaskRequest{
		Title: "Pour foundation", Priority: "high",
		PlannedStart: "2026-01-10", PlannedEnd: "2026-01-12",
		EstimatedHours: "8.5", SortOrder: 2,
	}
	title, description, priority, start, end, estimate, order, err := validateTrackerTaskRequest(request)
	if err != nil {
		t.Fatalf("validateTrackerTaskRequest() error = %v", err)
	}
	if title != request.Title || description.Valid || priority != "high" ||
		!start.Valid || !end.Valid || !estimate.Valid || estimate.String != "8.50" || order != 2 {
		t.Fatalf("unexpected normalized task fields: title=%q description=%+v priority=%q start=%+v end=%+v estimate=%+v order=%d",
			title, description, priority, start, end, estimate, order)
	}

	request.PlannedEnd = "2026-01-09"
	if _, _, _, _, _, _, _, err := validateTrackerTaskRequest(request); err == nil {
		t.Fatal("expected an error when planned end precedes planned start")
	}
}

func TestTrackerDependencyWouldCycle(t *testing.T) {
	tests := []struct {
		name      string
		taskID    uint64
		proposed  []uint64
		existing  []db.ListProjectTrackerTaskDependencyIDsRow
		wantCycle bool
	}{
		{
			name:      "rejects a dependency path back to the task",
			taskID:    3,
			proposed:  []uint64{1},
			existing:  []db.ListProjectTrackerTaskDependencyIDsRow{{TaskID: 1, DependsOnTaskID: 2}, {TaskID: 2, DependsOnTaskID: 3}},
			wantCycle: true,
		},
		{
			name:      "does not consider the task's replaced edges",
			taskID:    1,
			proposed:  []uint64{2},
			existing:  []db.ListProjectTrackerTaskDependencyIDsRow{{TaskID: 1, DependsOnTaskID: 3}, {TaskID: 2, DependsOnTaskID: 3}},
			wantCycle: false,
		},
		{
			name:      "accepts an acyclic dependency",
			taskID:    1,
			proposed:  []uint64{2},
			existing:  []db.ListProjectTrackerTaskDependencyIDsRow{{TaskID: 2, DependsOnTaskID: 3}},
			wantCycle: false,
		},
		{
			name:      "rejects self dependency",
			taskID:    4,
			proposed:  []uint64{4},
			wantCycle: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := trackerDependencyWouldCycle(test.taskID, test.proposed, test.existing); got != test.wantCycle {
				t.Fatalf("trackerDependencyWouldCycle() = %v, want %v", got, test.wantCycle)
			}
		})
	}
}
