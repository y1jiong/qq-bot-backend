package command

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	v1 "qq-bot-backend/api/command/v1"
	botlogic "qq-bot-backend/internal/logic/bot"
	_ "qq-bot-backend/internal/logic/command"
	_ "qq-bot-backend/internal/logic/token"
	"qq-bot-backend/internal/service"

	"github.com/bytedance/sonic"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/glog"
	"github.com/gogf/gf/v2/util/guid"
)

type commandTokenStub struct {
	service.IToken
	token, name    string
	ownerId, botId int64
	loginUpdated   bool
}

func (s *commandTokenStub) IsCorrectToken(_ context.Context, token string) (bool, string, int64, int64) {
	return token == s.token, s.name, s.ownerId, s.botId
}

func (s *commandTokenStub) UpdateLoginTime(_ context.Context, _ string) {
	s.loginUpdated = true
}

type commandBotStub struct {
	service.IBot
	botId int64
	ctx   context.Context
}

func (s *commandBotStub) LoadConnection(botId int64) context.Context {
	if botId != s.botId {
		return nil
	}
	return s.ctx
}

type commandFunc func(context.Context, string) (bool, string)

func (f commandFunc) TryCommand(ctx context.Context, command string) (bool, string) {
	return f(ctx, command)
}

func TestCommandPreservesBotIdentityForScheduledRequests(t *testing.T) {
	level := g.Log().GetLevel()
	g.Log().SetLevel(glog.LEVEL_NONE)
	t.Cleanup(func() { g.Log().SetLevel(level) })

	// Registry overrides are deliberately serial; restore the real services even
	// on failure so other tests in this package cannot inherit these mocks.
	oldBot, oldToken, oldCommand := service.Bot(), service.Token(), service.Command()
	t.Cleanup(func() {
		service.RegisterBot(oldBot)
		service.RegisterToken(oldToken)
		service.RegisterCommand(oldCommand)
	})

	for _, async := range []bool{false, true} {
		t.Run(fmt.Sprintf("async=%t", async), func(t *testing.T) {
			const ownerId, botId, groupId int64 = 123, 456, 789
			realBot := botlogic.New()
			// A connection can retain the last incoming event's request context.
			// The API must replace it with the token's bound identity.
			staleReq, err := sonic.GetFromString(`{"self_id":999,"user_id":998,"group_id":997}`)
			if err != nil {
				t.Fatal(err)
			}
			connectionCtx := realBot.CtxWithReqNode(context.Background(), &staleReq)
			service.RegisterBot(&commandBotStub{IBot: realBot, botId: botId, ctx: connectionCtx})
			token := &commandTokenStub{
				token: guid.S(), name: "cron-regression", ownerId: ownerId, botId: botId,
			}
			service.RegisterToken(token)
			type invocation struct {
				ctx     context.Context
				command string
			}
			invoked := make(chan invocation, 1)
			service.RegisterCommand(commandFunc(func(ctx context.Context, command string) (bool, string) {
				invoked <- invocation{ctx: ctx, command: command}
				return true, "created"
			}))
			req := &v1.CommandReq{
				Token: token.token, Command: "/crontab add daily 0 8 * * * /help",
				GroupId: groupId, Async: async, Timestamp: time.Now().Unix(),
			}
			message := fmt.Sprintf("%s%s%d%d%t%t", req.Token, req.Command, req.GroupId, req.Timestamp, req.ChatEcho, req.Async)
			mac := hmac.New(sha256.New, []byte(token.name))
			_, _ = mac.Write([]byte(message))
			req.Signature = base64.StdEncoding.EncodeToString(mac.Sum(nil))

			res, err := (&ControllerV1{}).Command(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			wantMessage := "created"
			if async {
				wantMessage = "async"
			}
			if res == nil || res.Message != wantMessage {
				t.Fatalf("response = %#v, want message %q", res, wantMessage)
			}
			if !token.loginUpdated {
				t.Error("successful authenticated request did not update login time")
			}
			var got invocation
			select {
			case got = <-invoked:
			case <-time.After(2 * time.Second):
				t.Fatal("command was not dispatched")
			}
			if got.command != req.Command {
				t.Errorf("dispatched command = %q, want %q", got.command, req.Command)
			}
			// These are the actual Bot implementations, not mocked getters.
			if id := realBot.GetSelfId(got.ctx); id != botId {
				t.Errorf("GetSelfId() = %d, want bound bot %d", id, botId)
			}
			if id := realBot.GetUserId(got.ctx); id != ownerId {
				t.Errorf("GetUserId() = %d, want token owner %d", id, ownerId)
			}
			if id := realBot.GetGroupId(got.ctx); id != groupId {
				t.Errorf("GetGroupId() = %d, want requested group %d", id, groupId)
			}
			// Cron creation persists CloneReqNode, so assert the bot identity
			// survives cloning, serialization and reconstruction as well.
			clone := realBot.CloneReqNode(got.ctx)
			if clone == nil {
				t.Fatal("CloneReqNode returned nil for an API command")
			}
			raw, err := clone.Raw()
			if err != nil {
				t.Fatal(err)
			}
			restored, err := sonic.GetFromString(raw)
			if err != nil {
				t.Fatal(err)
			}
			futureCtx := realBot.CtxWithReqNode(context.Background(), &restored)
			if id := realBot.GetSelfId(futureCtx); id != botId {
				t.Errorf("persisted request bot = %d, want %d; request=%s", id, botId, raw)
			}
			if realBot.GetUserId(futureCtx) != ownerId || realBot.GetGroupId(futureCtx) != groupId {
				t.Errorf("persisted request lost sender/group identity: %s", raw)
			}
		})
	}
}
