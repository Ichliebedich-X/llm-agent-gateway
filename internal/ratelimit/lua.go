package ratelimit

import "github.com/redis/go-redis/v9"

// fixedWindowScript 使用 Lua 原子执行固定窗口计数
var fixedWindowScript = redis.NewScript(`local current = redis.call("INCR",KEYS[1])
if current == 1 then
	redis.call("PEXPIRE",KAEYS[1],ARGV[1])
end 

local ttl = redis.call("PTTL",KEYS[1])

return {current,ttl}
`)
