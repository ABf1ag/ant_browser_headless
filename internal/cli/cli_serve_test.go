package cli

import (
	"strings"
	"testing"
)

func TestParseServeCommand(t *testing.T) {
	opts, err := Parse([]string{"serve"})
	if err != nil {
		t.Fatalf("Parse(serve): %v", err)
	}
	if !opts.Serve || opts.Headless || opts.InstancesDir != "" || opts.HTTPPort != 0 {
		t.Errorf("opts = %+v, want only Serve set", opts)
	}

	opts, err = Parse([]string{"serve", "--instances-dir", "./instances", "--http", "19877", "--api-key", "secret"})
	if err != nil {
		t.Fatalf("Parse(serve ...): %v", err)
	}
	if !opts.Serve || opts.InstancesDir != "./instances" || opts.HTTPPort != 19877 || opts.APIKey != "secret" {
		t.Errorf("opts = %+v", opts)
	}

	// 写成 --name=value 也可以；--config / --set 照常可用。
	opts, err = Parse([]string{"serve", "--instances-dir=/srv/i", "--http=20000", "--config", "a.yaml", "--set", "logging.level=debug"})
	if err != nil {
		t.Fatalf("Parse(serve --instances-dir=...): %v", err)
	}
	if opts.InstancesDir != "/srv/i" || opts.HTTPPort != 20000 || opts.ConfigFile != "a.yaml" || len(opts.Sets) != 1 {
		t.Errorf("opts = %+v", opts)
	}
}

func TestParseServeCommandErrors(t *testing.T) {
	cases := map[string][]string{
		"port not a number":     {"serve", "--http", "abc"},
		"port out of range":     {"serve", "--http", "70000"},
		"port zero":             {"serve", "--http", "0"},
		"port missing value":    {"serve", "--http"},
		"port twice":            {"serve", "--http", "1", "--http", "2"},
		"dir empty":             {"serve", "--instances-dir", "  "},
		"dir missing value":     {"serve", "--instances-dir"},
		"dir twice":             {"serve", "--instances-dir", "a", "--instances-dir", "b"},
		"with headless":         {"serve", "--headless"},
		"with start":            {"serve", "--start", "--port", "19876", "--profile", "a"},
		"with profile":          {"serve", "--profile", "a"},
		"with fingerprint only": {"serve", "--fingerprint", "--fingerprint-platform=linux"},
		"with launch":           {"serve", "--launch"},
		"with port":             {"serve", "--port", "19876"},
		"dir without serve":     {"--headless", "--instances-dir", "./instances"},
		"http without serve":    {"--http", "19876"},
		"serve not first":       {"--headless", "serve"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(args)
			if err == nil {
				t.Fatalf("Parse(%v) succeeded, want an error", args)
			}
			if !strings.Contains(err.Error(), "--") && name != "serve not first" {
				t.Errorf("error %q should name the offending option", err.Error())
			}
		})
	}
}

func TestHelpTextMentionsServeCommand(t *testing.T) {
	for _, text := range []string{"ant-browser serve", "--instances-dir", "--http", "/api/instances/{id}/start", "/api/users/{owner}/online"} {
		if !strings.Contains(HelpText, text) {
			t.Errorf("help text does not mention %s", text)
		}
	}
}
