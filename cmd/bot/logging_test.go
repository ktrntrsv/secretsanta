package main

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type fakeHTTPClient func(*http.Request) (*http.Response, error)

func (f fakeHTTPClient) Do(req *http.Request) (*http.Response, error) { return f(req) }

func TestLoggingRedactsTokenInApplicationAndTelegramLogs(t *testing.T) {
	const token = "123456:fake_token_for_tests"
	var output bytes.Buffer
	original := log.Writer()
	t.Cleanup(func() { log.SetOutput(original) })
	log.SetOutput(&output)
	configureLogging(token)

	// Reproduce the URL-bearing transport error during startup without a network call.
	failingClient := fakeHTTPClient(func(req *http.Request) (*http.Response, error) {
		return nil, &url.Error{Op: "Post", URL: req.URL.String(), Err: errors.New("test network failure")}
	})
	_, err := tgbotapi.NewBotAPIWithClient(token, tgbotapi.APIEndpoint, failingClient)
	if err == nil {
		t.Fatal("expected startup error")
	}
	log.Printf("startup: %v", err)
	log.Printf("encoded: %s", url.QueryEscape(token))
	startupLog := output.String()
	if strings.Contains(startupLog, token) || strings.Contains(startupLog, url.QueryEscape(token)) {
		t.Fatal("application log leaked token")
	}
	if !strings.Contains(startupLog, "bot[REDACTED]/getMe") || !strings.Contains(startupLog, "test network failure") {
		t.Fatal("redaction lost useful error context")
	}

	api, err := tgbotapi.NewBotAPIWithClient(token, tgbotapi.APIEndpoint, fakeHTTPClient(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"Test"}}`))}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	output.Reset()
	api.Debug = true
	api.Client = failingClient
	_, _ = api.MakeRequest("test", tgbotapi.Params{"probe": token})
	if got := output.String(); strings.Contains(got, token) || !strings.Contains(got, "probe:[REDACTED]") {
		t.Fatal("Telegram library does not use redacted logging")
	}
}
