package middleware

import (
	"net/http"
	"qq-bot-backend/internal/consts"
	"qq-bot-backend/internal/service"
	"qq-bot-backend/utility"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/net/ghttp"
)

type sMiddleware struct{}

func New() *sMiddleware {
	return &sMiddleware{}
}

func init() {
	service.RegisterMiddleware(New())
}

func (s *sMiddleware) ErrCodeToHttpStatus(r *ghttp.Request) {
	r.Middleware.Next()

	if err := r.GetError(); err != nil {
		if code := gerror.Code(err); code != gcode.CodeNil && code.Code() >= 100 && code.Code() < 600 {
			r.Response.WriteHeader(code.Code())
		}
	}
}

func (s *sMiddleware) RateLimit(r *ghttp.Request) {
	if limited, _ := utility.AutoLimit(r.Context(), "middleware_rate_limit", r.GetRemoteIp(),
		5*consts.MaxSendMessageCount, time.Minute); limited {
		r.Response.WriteHeader(http.StatusTooManyRequests)
		return
	}

	r.Middleware.Next()
}
