package modeladapter

import (
	"encoding/json"
	"strings"
)

// openAIStreamText 宽松解码兼容网关的附加字段：同一个 code，有的发字符串、有的发数字。
// 类型不符只忽略这个字段，不能让整条流变成解码错误、盖掉上游原话。
type openAIStreamText string

func (text *openAIStreamText) UnmarshalJSON(data []byte) error {
	var literal string
	if json.Unmarshal(data, &literal) == nil {
		*text = openAIStreamText(literal)
		return nil
	}
	var number json.Number
	if json.Unmarshal(data, &number) == nil {
		*text = openAIStreamText(number.String())
	}
	return nil
}

// openAIStreamErrorBody 是 Chat 与 Responses 流内错误帧共用的 error 对象。
type openAIStreamErrorBody struct {
	Message openAIStreamText `json:"message"`
	Type    openAIStreamText `json:"type"`
	Code    openAIStreamText `json:"code"`
}

// UnmarshalJSON 容忍 error 不是对象的网关：字符串就是上游原话，其他类型保留原始 JSON。
func (body *openAIStreamErrorBody) UnmarshalJSON(data []byte) error {
	type fields openAIStreamErrorBody // 不带方法的同构类型，避免递归
	var object fields
	if json.Unmarshal(data, &object) == nil {
		*body = openAIStreamErrorBody(object)
		return nil
	}
	var message string
	if json.Unmarshal(data, &message) != nil {
		message = string(data)
	}
	*body = openAIStreamErrorBody{Message: openAIStreamText(message)}
	return nil
}

// openAIToolCallDelta 是 Chat 流里的一个工具调用分片；部分兼容端点不带 index。
type openAIToolCallDelta struct {
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// openAIChatToolCalls 把工具调用分片归到各自的累加器，按数值序号收尾。
type openAIChatToolCalls struct {
	slots   map[int]*openAIToolAccumulator
	indexes map[string]int
	current int
}

func newOpenAIChatToolCalls() *openAIChatToolCalls {
	return &openAIChatToolCalls{slots: make(map[int]*openAIToolAccumulator), indexes: make(map[string]int)}
}

// accumulator 返回分片所属的累加器。有 index 就只认 index（部分服务端每片都换一个 id）；
// 没有 index 时，带着新 id 和函数名的分片另开一个，其余接在最近一个后面。
func (calls *openAIChatToolCalls) accumulator(delta openAIToolCallDelta) *openAIToolAccumulator {
	id := strings.TrimSpace(delta.ID)
	known, seen := calls.indexes[id]
	switch {
	case delta.Index != nil:
		calls.current = *delta.Index
	case id != "" && seen:
		calls.current = known
	case id != "" && strings.TrimSpace(delta.Function.Name) != "":
		calls.current = calls.nextIndex()
	}
	if id != "" {
		calls.indexes[id] = calls.current
	}
	slot, ok := calls.slots[calls.current]
	if !ok {
		slot = &openAIToolAccumulator{}
		calls.slots[calls.current] = slot
	}
	return slot
}

func (calls *openAIChatToolCalls) nextIndex() int {
	next := 0
	for index := range calls.slots {
		next = max(next, index+1)
	}
	return next
}
