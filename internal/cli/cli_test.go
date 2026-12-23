package cli

import (
	"errors"
	"strings"
	"testing"
)

func TestParseHeadlessAlone(t *testing.T) {
	opts, err := Parse([]string{"--headless"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.Headless {
		t.Fatal("expected Headless to be true")
	}
	if opts.Port != 0 || opts.APIKey != "" || opts.HasProfile() || opts.Launch {
		t.Fatalf("expected no other options, got %+v", opts)
	}
}

func TestParseServerOptions(t *testing.T) {
	opts, err := Parse([]string{
		"--headless",
		"--port", "20000",
		"--api-key=secret",
		"--set", "logging.level=debug",
		"--set=update.enabled=false",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.Port != 20000 {
		t.Errorf("Port = %d, want 20000", opts.Port)
	}
	if opts.APIKey != "secret" {
		t.Errorf("APIKey = %q, want %q", opts.APIKey, "secret")
	}
	want := []string{"logging.level=debug", "update.enabled=false"}
	if len(opts.Sets) != len(want) {
		t.Fatalf("Sets = %v, want %v", opts.Sets, want)
	}
	for i := range want {
		if opts.Sets[i] != want[i] {
			t.Errorf("Sets[%d] = %q, want %q", i, opts.Sets[i], want[i])
		}
	}
}

func TestParseProfileOptions(t *testing.T) {
	opts, err := Parse([]string{
		"--headless",
		"--profile", "shop 1",
		"--code", "SHOP1",
		"--proxy", "socks5://127.0.0.1:1080",
		"--fingerprint", "--fingerprint-platform=linux",
		"--fingerprint", "--fingerprint-brand=Chrome",
		"--arg", "--no-sandbox",
		"--arg", "--window-size=1280,800",
		"--tag", "eu",
		"--url", "https://example.com",
		"--no-default-url",
		"--launch",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	profile := opts.Profile
	if profile.Name != "shop 1" {
		t.Errorf("Name = %q", profile.Name)
	}
	if profile.Code != "SHOP1" {
		t.Errorf("Code = %q", profile.Code)
	}
	if profile.Proxy != "socks5://127.0.0.1:1080" {
		t.Errorf("Proxy = %q", profile.Proxy)
	}
	if len(profile.FingerprintArgs) != 2 || profile.FingerprintArgs[0] != "--fingerprint-platform=linux" {
		t.Errorf("FingerprintArgs = %v", profile.FingerprintArgs)
	}
	if len(profile.LaunchArgs) != 2 || profile.LaunchArgs[1] != "--window-size=1280,800" {
		t.Errorf("LaunchArgs = %v", profile.LaunchArgs)
	}
	if len(profile.Tags) != 1 || profile.Tags[0] != "eu" {
		t.Errorf("Tags = %v", profile.Tags)
	}
	if len(profile.StartURLs) != 1 || !profile.SkipDefaultStartURLs {
		t.Errorf("StartURLs = %v, SkipDefaultStartURLs = %v", profile.StartURLs, profile.SkipDefaultStartURLs)
	}
	if !opts.HasProfile() || !opts.Launch {
		t.Errorf("HasProfile = %v, Launch = %v", opts.HasProfile(), opts.Launch)
	}
}

// 启动参数的值本身以 -- 开头，必须被当成值而不是下一个参数名。
func TestParseValueStartingWithDashes(t *testing.T) {
	opts, err := Parse([]string{"--profile", "p", "--arg", "--no-sandbox"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(opts.Profile.LaunchArgs) != 1 || opts.Profile.LaunchArgs[0] != "--no-sandbox" {
		t.Fatalf("LaunchArgs = %v, want [--no-sandbox]", opts.Profile.LaunchArgs)
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"positional", []string{"headless"}},
		{"unknown flag", []string{"--headles"}},
		{"port not a number", []string{"--port", "abc"}},
		{"port out of range", []string{"--port", "70000"}},
		{"port zero", []string{"--port", "0"}},
		{"missing value", []string{"--port"}},
		{"empty api key", []string{"--api-key", "  "}},
		{"set without equals", []string{"--set", "logging.level"}},
		{"set empty path", []string{"--set", "=debug"}},
		{"empty profile name", []string{"--profile", " "}},
		{"launch without profile", []string{"--launch"}},
		{"proxy without profile", []string{"--proxy", "socks5://127.0.0.1:1080"}},
		{"arg without profile", []string{"--arg", "--no-sandbox"}},
		{"no-default-url without profile", []string{"--no-default-url"}},
		{"headless with value", []string{"--headless=true"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.args)
			if err == nil {
				t.Fatalf("expected an error for %v", tc.args)
			}
			var cliErr *Error
			if !errors.As(err, &cliErr) {
				t.Fatalf("expected *cli.Error, got %T: %v", err, err)
			}
			if strings.TrimSpace(cliErr.Message) == "" {
				t.Fatal("expected a non-empty message")
			}
		})
	}
}

func TestHelpFlag(t *testing.T) {
	opts, err := Parse([]string{"--help"})
	if err != nil || !opts.Help {
		t.Fatalf("opts = %+v, err = %v", opts, err)
	}
	if !strings.Contains(HelpText, "--headless") || !strings.Contains(HelpText, "--profile") {
		t.Fatal("help text is missing the new options")
	}
}

func TestNoArgumentsKeepsGUIBehaviour(t *testing.T) {
	opts, err := Parse(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	profile := opts.Profile
	if opts.Headless || opts.Help || opts.Port != 0 || opts.APIKey != "" ||
		opts.Sets != nil || opts.Launch ||
		profile.Name != "" || profile.Code != "" || profile.UserDataDir != "" || profile.CoreID != "" ||
		profile.Proxy != "" || profile.FingerprintArgs != nil || profile.LaunchArgs != nil ||
		profile.Tags != nil || profile.StartURLs != nil || profile.SkipDefaultStartURLs {
		t.Fatalf("expected zero options, got %+v", opts)
	}
}

func TestParseConfigFile(t *testing.T) {
	for _, args := range [][]string{
		{"--headless", "--config", "./profiles/win.yaml"},
		{"--headless", "--config=./profiles/win.yaml"},
	} {
		opts, err := Parse(args)
		if err != nil {
			t.Fatalf("Parse(%v): %v", args, err)
		}
		if opts.ConfigFile != "./profiles/win.yaml" {
			t.Errorf("Parse(%v): ConfigFile = %q", args, opts.ConfigFile)
		}
	}
	if !strings.Contains(HelpText, "--config") {
		t.Error("help text does not mention --config")
	}
}

func TestParseConfigFileErrors(t *testing.T) {
	for _, args := range [][]string{
		{"--config"},
		{"--config", "  "},
		{"--config", "a.yaml", "--config", "b.yaml"},
	} {
		if _, err := Parse(args); err == nil {
			t.Errorf("Parse(%v) succeeded, want an error", args)
		}
	}
}

func TestParseRemoteCommands(t *testing.T) {
	opts, err := Parse([]string{"--start", "--port", "19876", "--profile", "shop2"})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !opts.Start || opts.Stop || opts.List || opts.Headless {
		t.Errorf("flags = start=%v stop=%v list=%v headless=%v", opts.Start, opts.Stop, opts.List, opts.Headless)
	}
	if opts.Port != 19876 || opts.Profile.Name != "shop2" {
		t.Errorf("port = %d, profile = %q", opts.Port, opts.Profile.Name)
	}

	// --start 可以带实例参数和 --launch，它们会原样交给已在运行的无头进程。
	opts, err = Parse([]string{
		"--start", "--port=19877", "--api-key", "secret", "--profile", "shop3", "--launch",
		"--fingerprint", "--fingerprint-platform=windows", "--arg", "--no-sandbox",
		"--url", "https://example.com", "--proxy", "socks5://127.0.0.1:1080", "--tag", "a",
	})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if opts.Port != 19877 || opts.APIKey != "secret" || !opts.Launch {
		t.Errorf("port = %d, api key set = %v, launch = %v", opts.Port, opts.APIKey != "", opts.Launch)
	}
	if len(opts.Profile.FingerprintArgs) != 1 || len(opts.Profile.LaunchArgs) != 1 || len(opts.Profile.StartURLs) != 1 {
		t.Errorf("profile = %+v", opts.Profile)
	}

	// --list 不需要实例名；--stop 需要。
	opts, err = Parse([]string{"--list", "--port", "19876"})
	if err != nil || !opts.List || opts.Start || opts.Stop {
		t.Errorf("Parse(--list): list=%v err=%v", opts.List, err)
	}
	if opts, err = Parse([]string{"--stop", "--port", "19876", "--profile", "shop2"}); err != nil || !opts.Stop {
		t.Errorf("Parse(--stop): stop=%v err=%v", opts.Stop, err)
	}
}

func TestParseRemoteCommandErrors(t *testing.T) {
	for _, args := range [][]string{
		{"--start"},                                                    // 缺少端口和实例
		{"--start", "--profile", "shop2"},                              // 缺少端口
		{"--start", "--port", "19876"},                                 // 缺少实例
		{"--list", "--port", "19876", "--profile", "shop2"},            // --list 不接受实例
		{"--stop", "--port", "19876"},                                  // 缺少实例
		{"--headless", "--start", "--port", "19876", "--profile", "a"}, // 不能与 --headless 同时使用
		{"--start", "--stop", "--port", "19876", "--profile", "a"},     // 只能选用其中一个
		{"--start", "--port", "19876", "--profile", "a", "--config", "x.yaml"},
		{"--start", "--port", "19876", "--profile", "a", "--set", "logging.level=debug"},
		{"--list", "--port", "19876", "--set", "logging.level=debug"},
		{"--start=x", "--port", "19876", "--profile", "a"},
	} {
		if _, err := Parse(args); err == nil {
			t.Errorf("Parse(%v) succeeded, want an error", args)
		}
	}
}

func TestHelpTextMentionsRemoteCommands(t *testing.T) {
	for _, text := range []string{"--start", "--stop", "--list"} {
		if !strings.Contains(HelpText, text) {
			t.Errorf("help text does not mention %s", text)
		}
	}
}
