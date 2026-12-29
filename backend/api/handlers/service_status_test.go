package handlers

import (
	"testing"

	"github.com/hibiken/asynq"
)

func TestTakesMessages(t *testing.T) {
	tasks := &asynq.ServerInfo{Status: "active", Queues: map[string]int{"agent_tasks": 1}}
	stopping := &asynq.ServerInfo{Status: "stopped", Queues: map[string]int{"default": 3}}
	messages := &asynq.ServerInfo{Status: "active", Queues: map[string]int{"default": 3}}
	if takesMessages([]*asynq.ServerInfo{tasks, stopping}) {
		t.Error("a task server or a stopped server counts as the message worker")
	}
	if !takesMessages([]*asynq.ServerInfo{tasks, messages}) {
		t.Error("the message worker is not seen")
	}
}

func TestChannelSyncStatus(t *testing.T) {
	for _, tc := range []struct {
		total, failed int64
		want          string
	}{
		{0, 0, serviceOff},
		{3, 0, serviceOK},
		{3, 1, serviceWarn},
		{3, 3, serviceError},
	} {
		if got := channelSyncStatus(tc.total, tc.failed); got != tc.want {
			t.Errorf("channelSyncStatus(%d, %d) = %s, want %s", tc.total, tc.failed, got, tc.want)
		}
	}
}
