package httpapi

import (
	"net/http"

	"llm-agent-gateway/internal/apidocs"
)

/*
路由（Router）
可以把它理解成一个“请求分发员”：
客户端访问 GET /health，就交给 healthHandler
客户端访问 GET /ready，就交给 readyHandler
客户端访问不存在的路径，就返回 404
Go 标准库里负责这件事的组件叫 http.ServeMux。它本质上就是一张路由表
*/

// NewRouter 创建路由表，并注入 Chat Handler 所需的 Gateway
func NewRouter(
	gw ChatGateway,
	chatMiddlewares ...func(http.Handler) http.Handler,
) *http.ServeMux {
	//NewServeMUx()创建路由表，mux是表的变量名
	mux := http.NewServeMux()
	apidocs.Register(mux)

	//健康检查不经过 APIKEY 认证和 Chat 限流
	mux.HandleFunc("GET /health", healthHandler)
	mux.HandleFunc("GET /ready", readyHandler)
	/*
		HandleFunc：注册一个请求处理规则
		"GET /health"：规定请求方法必须是 GET，路径必须是 /health；healthHandler：匹配成功后执行的函数
		所以这行代码相当于告诉 Go：“有人通过 GET 访问 /health，就调用 healthHandler”
	*/

	//创建Chat Handler
	var chatHandler http.Handler = NewChatHandler(gw)

	// 按传入顺序应用 Middleware
	for i := len(chatMiddlewares) - 1; i >= 0; i-- {
		chatHandler = chatMiddlewares[i](chatHandler)
	}

	//Chat 接口路由
	//NewChatHandler(gw)：创建 Chat Handler，并把 Gateway 传进去
	//mux.Handle(...)：将这个 Handler 注册到指定路径
	mux.Handle("/v1/chat/completions", chatHandler)

	//返回路由表
	return mux
}
