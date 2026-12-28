package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const flybaseLimit = 64 << 20

type flybaseTool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations json.RawMessage `json:"annotations,omitempty"`
}

type flybaseSchema struct {
	Properties map[string]flybaseProperty `json:"properties"`
	Required   []string                   `json:"required"`
}

type flybaseProperty struct {
	Type  json.RawMessage   `json:"type"`
	AnyOf []flybaseProperty `json:"anyOf"`
	Items *flybaseProperty  `json:"items"`
}

type flybaseToolSummary struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Arguments   []string `json:"arguments"`
	Required    []string `json:"required,omitempty"`
}

type flybaseResult struct {
	Source    string                     `json:"source_url"`
	Tool      string                     `json:"tool"`
	Arguments map[string]json.RawMessage `json:"arguments"`
	Summary   string                     `json:"summary,omitempty"`
	Data      json.RawMessage            `json:"data,omitempty"`
	Content   []json.RawMessage          `json:"content,omitempty"`
}

func runFlyBase(ctx context.Context, args []string, out io.Writer, client geoClient, fail func(int, error) int) int {
	if len(args) == 0 || (args[0] != "tools" && args[0] != "call") {
		return fail(2, errors.New("expected flybase tools [NAME] or flybase call TOOL; run schades --help"))
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var result any
	if args[0] == "tools" {
		if len(args) > 2 || (len(args) == 2 && (args[1] == "" || strings.HasPrefix(args[1], "-"))) {
			return fail(2, errors.New("expected flybase tools [NAME]"))
		}
		tools, err := client.flybaseTools(ctx)
		if err != nil {
			return fail(1, err)
		}
		if len(args) == 2 {
			tool, err := findFlyBaseTool(tools, args[1])
			if err != nil {
				return fail(2, err)
			}
			result = tool
		} else {
			list := make([]flybaseToolSummary, 0, len(tools))
			for _, tool := range tools {
				schema, err := tool.schema()
				if err != nil {
					return fail(1, err)
				}
				list = append(list, flybaseToolSummary{
					tool.Name, tool.Description, slices.Sorted(maps.Keys(schema.Properties)), schema.Required,
				})
			}
			result = map[string]any{"source_url": client.flybase, "total": len(list), "tools": list}
		}
	} else {
		if len(args) < 2 || args[1] == "" || strings.HasPrefix(args[1], "-") {
			return fail(2, errors.New("expected flybase call TOOL [--arg NAME=VALUE ...] [--args-file PATH]"))
		}
		flags := flag.NewFlagSet("flybase call", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		values := map[string][]string{}
		flags.Func("arg", "tool argument as NAME=VALUE (repeat a name for a list)", func(raw string) error {
			name, value, ok := strings.Cut(raw, "=")
			if !ok || name == "" {
				return fmt.Errorf("expected NAME=VALUE, got %q", raw)
			}
			values[name] = append(values[name], value)
			return nil
		})
		path := flags.String("args-file", "", "JSON file containing an object of tool arguments")
		if err := flags.Parse(args[2:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprintln(out, geoUsage)
				return 0
			}
			return fail(2, err)
		}
		if flags.NArg() != 0 {
			return fail(2, fmt.Errorf("unexpected argument %q; use --arg NAME=VALUE", flags.Arg(0)))
		}
		arguments := map[string]json.RawMessage{}
		if *path != "" {
			data, err := os.ReadFile(*path)
			if err != nil {
				return fail(2, err)
			}
			// Windows PowerShell writes a byte order mark by default.
			data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
			if err := json.Unmarshal(data, &arguments); err != nil || arguments == nil {
				return fail(2, fmt.Errorf("--args-file %s must contain one UTF-8 JSON object", *path))
			}
		}
		tools, err := client.flybaseTools(ctx)
		if err != nil {
			return fail(1, err)
		}
		tool, err := findFlyBaseTool(tools, args[1])
		if err != nil {
			return fail(2, err)
		}
		// --arg wins, so a saved request can be paged by changing its offset.
		if err := tool.addArguments(arguments, values); err != nil {
			return fail(2, err)
		}
		result, err = client.flybaseCall(ctx, tool.Name, arguments)
		if err != nil {
			return fail(1, err)
		}
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return fail(1, err)
	}
	return 0
}

func findFlyBaseTool(tools []flybaseTool, name string) (flybaseTool, error) {
	for _, tool := range tools {
		if tool.Name == name {
			return tool, nil
		}
	}
	return flybaseTool{}, fmt.Errorf("FlyBase has no tool %q; run schades flybase tools", name)
}

func (t flybaseTool) schema() (flybaseSchema, error) {
	var schema flybaseSchema
	if err := json.Unmarshal(t.InputSchema, &schema); err != nil {
		return schema, fmt.Errorf("unsupported FlyBase schema for %s: %w", t.Name, err)
	}
	return schema, nil
}

func (t flybaseTool) addArguments(arguments map[string]json.RawMessage, values map[string][]string) error {
	schema, err := t.schema()
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		property, ok := schema.Properties[name]
		if !ok {
			return fmt.Errorf("%s has no argument %q; expected one of: %s", t.Name, name,
				strings.Join(slices.Sorted(maps.Keys(schema.Properties)), ", "))
		}
		if arguments[name], err = property.encode(values[name]); err != nil {
			return fmt.Errorf("%s argument %q: %w", t.Name, name, err)
		}
	}
	return nil
}

func (p flybaseProperty) types() []string {
	var many []string
	var one string
	if json.Unmarshal(p.Type, &one) == nil && one != "" {
		many = []string{one}
	} else {
		_ = json.Unmarshal(p.Type, &many)
	}
	for _, option := range p.AnyOf {
		many = append(many, option.types()...)
	}
	return many
}

// FlyBase rejects quoted numbers and booleans, so encode by declared type.
func (p flybaseProperty) encode(values []string) (json.RawMessage, error) {
	types := p.types()
	if slices.Contains(types, "array") {
		if len(values) == 1 && strings.HasPrefix(strings.TrimSpace(values[0]), "[") {
			if !json.Valid([]byte(values[0])) {
				return nil, errors.New("invalid JSON array; repeat --arg for each item or use --args-file")
			}
			return json.RawMessage(values[0]), nil
		}
		items := make([]json.RawMessage, len(values))
		for i, value := range values {
			item := flybaseProperty{Type: json.RawMessage(`"string"`)}
			if p.Items != nil {
				item = *p.Items
			}
			var err error
			if items[i], err = item.encode([]string{value}); err != nil {
				return nil, err
			}
		}
		return json.Marshal(items)
	}
	if len(values) != 1 {
		return nil, errors.New("accepts only one value")
	}
	if len(types) == 0 || slices.Contains(types, "string") {
		return json.Marshal(values[0])
	}
	if !json.Valid([]byte(values[0])) {
		return nil, fmt.Errorf("expected %s, got %q", strings.Join(types, " or "), values[0])
	}
	return json.RawMessage(values[0]), nil
}

func (c geoClient) flybaseTools(ctx context.Context) ([]flybaseTool, error) {
	var tools []flybaseTool
	params := map[string]any{}
	for range 20 {
		var page struct {
			Tools []flybaseTool `json:"tools"`
			Next  string        `json:"nextCursor"`
		}
		if err := c.flybaseRPC(ctx, "tools/list", params, &page); err != nil {
			return nil, err
		}
		tools = append(tools, page.Tools...)
		if page.Next == "" {
			if len(tools) == 0 {
				return nil, errors.New("FlyBase returned no tools")
			}
			return tools, nil
		}
		params["cursor"] = page.Next
	}
	return nil, errors.New("FlyBase tool list did not end")
}

func (c geoClient) flybaseCall(ctx context.Context, name string, arguments map[string]json.RawMessage) (*flybaseResult, error) {
	var reply struct {
		Content    []json.RawMessage `json:"content"`
		Structured json.RawMessage   `json:"structuredContent"`
		IsError    bool              `json:"isError"`
	}
	if err := c.flybaseRPC(ctx, "tools/call", map[string]any{"name": name, "arguments": arguments}, &reply); err != nil {
		return nil, err
	}
	result := &flybaseResult{Source: c.flybase, Tool: name, Arguments: arguments}
	var text []string
	for _, raw := range reply.Content {
		var item struct{ Type, Text string }
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("invalid FlyBase tool content: %w", err)
		}
		if item.Type == "text" {
			text = append(text, item.Text)
		} else {
			result.Content = append(result.Content, raw)
		}
	}
	result.Summary, result.Data = splitFlyBaseText(strings.Join(text, "\n\n"))
	if reply.IsError {
		message := result.Summary
		var detail struct{ Error, Message string }
		if json.Unmarshal(result.Data, &detail) == nil && detail.Message != "" {
			message = detail.Message
		} else if message == "" {
			message = string(result.Data)
		}
		return nil, fmt.Errorf("FlyBase %s failed: %s", name, message)
	}
	if len(reply.Structured) != 0 && string(reply.Structured) != "null" {
		result.Data = reply.Structured
	}
	if result.Summary == "" && result.Data == nil && result.Content == nil {
		return nil, fmt.Errorf("FlyBase %s returned no content", name)
	}
	return result, nil
}

// FlyBase sends a one-line summary, a blank line, then the JSON record. Text in
// any other shape is kept whole as the summary.
func splitFlyBaseText(text string) (string, json.RawMessage) {
	for at := 0; ; {
		body := strings.TrimSpace(text[at:])
		if (strings.HasPrefix(body, "{") || strings.HasPrefix(body, "[")) && json.Valid([]byte(body)) {
			return strings.TrimSpace(text[:at]), json.RawMessage(body)
		}
		next := strings.Index(text[at:], "\n\n")
		if next < 0 {
			return strings.TrimSpace(text), nil
		}
		at += next + 2
	}
}

// The FlyBase endpoint is stateless and documents bare requests, so no
// initialize handshake or session is needed.
func (c geoClient) flybaseRPC(ctx context.Context, method string, params, result any) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.flybase, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "schades")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		res, err := c.http.Do(req)
		if err != nil {
			return fmt.Errorf("request to FlyBase failed: %w", err)
		}
		// Both statuses mean the request was turned away, so it is safe to resend.
		if (res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable) && attempt < 2 {
			res.Body.Close()
			delay := time.Duration(attempt+1) * time.Second
			if seconds, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && seconds > 0 {
				delay = time.Duration(min(seconds, 60)) * time.Second
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			continue
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("FlyBase request failed: HTTP %d %s", res.StatusCode, http.StatusText(res.StatusCode))
		}
		return readFlyBaseReply(res, result)
	}
}

func readFlyBaseReply(res *http.Response, result any) error {
	limited := &io.LimitedReader{R: res.Body, N: flybaseLimit + 1}
	type envelope struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	var reply envelope
	mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	var err error
	if mediaType == "text/event-stream" {
		// MCP servers may stream notifications before the matching response.
		err = readSSE(limited, func(data []byte) (bool, error) {
			reply = envelope{}
			if err := json.Unmarshal(data, &reply); err != nil {
				return false, err
			}
			return string(reply.ID) == "1" && (reply.Result != nil || reply.Error != nil), nil
		})
	} else {
		err = json.NewDecoder(limited).Decode(&reply)
	}
	if limited.N <= 0 {
		return errors.New("FlyBase reply exceeded 64 MiB; request a smaller page")
	}
	if err != nil {
		return fmt.Errorf("invalid FlyBase response: %w", err)
	}
	if reply.Error != nil {
		return fmt.Errorf("FlyBase rejected the request: %s (%d)", reply.Error.Message, reply.Error.Code)
	}
	if reply.Result == nil {
		return errors.New("FlyBase returned no result")
	}
	return json.Unmarshal(reply.Result, result)
}

func readSSE(r io.Reader, done func([]byte) (bool, error)) error {
	reader := bufio.NewReader(r)
	var data []string
	for {
		line, err := reader.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			data = append(data, strings.TrimPrefix(value, " "))
		}
		if (line == "" || err != nil) && len(data) > 0 {
			ok, parseErr := done([]byte(strings.Join(data, "\n")))
			if ok || parseErr != nil {
				return parseErr
			}
			data = nil
		}
		if err == io.EOF {
			return errors.New("stream ended before the response")
		}
		if err != nil {
			return err
		}
	}
}
