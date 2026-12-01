package crontab

import (
	"context"
	"errors"
	"testing"

	"qq-bot-backend/internal/model/entity"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/glog"
	"github.com/gogf/gf/v2/os/gtime"
)

func TestQueryReturnRes(t *testing.T) {
	level := g.Log().GetLevel()
	g.Log().SetLevel(glog.LEVEL_NONE)
	t.Cleanup(func() { g.Log().SetLevel(level) })

	task := &entity.Crontab{
		Name:       "daily",
		Expression: "0 8 * * *",
		CreatorId:  123,
		BotId:      456,
		Request:    `{"self_id":456,"raw_message":"/help"}`,
		CreatedAt:  gtime.New("2026-12-01 08:00:00"),
	}
	for _, tt := range []struct {
		name      string
		creatorId int64
		task      *entity.Crontab
		err       error
		want      string
	}{
		{
			name: "unknown task",
			want: "未找到任务",
		},
		{
			name:      "task excluded by creator filter",
			creatorId: 999,
			want:      "未找到任务",
		},
		{
			name: "query failure",
			err:  errors.New("query failed"),
		},
		{
			name:      "existing task",
			creatorId: task.CreatorId,
			task:      task,
			want: "name: daily\nexpression: 0 8 * * *\ncreator_id: 123\nbot_id: 456\n" +
				`request: {"self_id":456,"raw_message":"/help"}` + "\ncreated_at: 2026-12-01 08:00:00",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			calls := 0
			query := func(gotCtx context.Context, name string, creatorId int64) (*entity.Crontab, error) {
				calls++
				if gotCtx != ctx || name != "daily" || creatorId != tt.creatorId {
					t.Fatalf("query arguments = (%v, %q, %d), want original context, daily, %d", gotCtx, name, creatorId, tt.creatorId)
				}
				return tt.task, tt.err
			}
			// A successful query with a nil task must return a not-found result,
			// not dereference nil (including tasks hidden by the creator filter).
			if got := queryReturnRes(ctx, "daily", tt.creatorId, query); got != tt.want {
				t.Errorf("queryReturnRes() = %q, want %q", got, tt.want)
			}
			if calls != 1 {
				t.Errorf("query calls = %d, want 1", calls)
			}
		})
	}
}
