package ais

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// modelConf is [profile.<name>.model]: how a harness is told which model to
// use, and how ais asks whether a model is available before it starts one.
type modelConf struct {
	// Flag is argv with {model} in it, put before the arguments you typed.
	Flag []string
	// Check is a command with {model} in it (and $AIS_MODEL in its env);
	// exit 0 means available. Empty: models are passed on unchecked.
	Check []string
	// Cache is how long a model found available stays known to be.
	Cache time.Duration
}

// builtinModelFlag is how the harnesses ais knows take a model.
var builtinModelFlag = []string{"--model", "{model}"}

// defaultModel in a fallback list means the harness's own default: no flag.
const defaultModel = "default"

// exitModelUnavailable is what ais run exits with when no model it was
// allowed to use is available, so a caller can tell it from other failures.
const exitModelUnavailable = 4

func modelSettings(v any, harness string, command []string) *modelConf {
	conf := &modelConf{Cache: 10 * time.Minute}
	if v != nil {
		t, ok := v.(map[string]any)
		if !ok {
			die("config: [profile.%s.model] must be a table", harness)
		}
		conf.Flag = stringList(t["flag"], "model.flag for "+harness)
		conf.Check = stringList(t["check"], "model.check for "+harness)
		if len(conf.Flag) > 0 && !anyContains(conf.Flag, "{model}") {
			die("config: model.flag for %s must contain {model} somewhere", harness)
		}
		if c, ok := t["cache"]; ok {
			s, _ := c.(string)
			d, err := time.ParseDuration(s)
			if err != nil || d < 0 {
				die("config: model.cache for %s must be a duration like \"10m\"", harness)
			}
			conf.Cache = d
		}
	}
	if len(conf.Flag) == 0 {
		for _, name := range []string{harness, filepath.Base(command[0])} {
			if _, known := harnesses[filepath.Base(name)]; known {
				conf.Flag = builtinModelFlag
				break
			}
		}
	}
	return conf
}

// modelArgv is the harness flags for model; none for the default ("").
func modelArgv(st settings, profile, model string) []string {
	if model == "" {
		return nil
	}
	if st.Model == nil || len(st.Model.Flag) == 0 {
		die(`profile %s cannot be given a model; give it flag = ["--model", "{model}"] under [profile.%s.model]`, profile, profile)
	}
	out := make([]string, 0, len(st.Model.Flag))
	for _, part := range st.Model.Flag {
		out = append(out, strings.ReplaceAll(part, "{model}", model))
	}
	return out
}

// chooseModel is the first of want and its fallbacks that is available: ""
// for the harness's default. It dies with exitModelUnavailable when none is.
func chooseModel(st settings, profile, want string, fallback []string) string {
	candidates := append([]string{want}, fallback...)
	var tried []string
	for _, m := range candidates {
		if m == defaultModel {
			if len(tried) > 0 {
				note("model %s not available for %s; using its default", strings.Join(tried, ", "), profile)
			}
			return ""
		}
		ok, why := modelAvailable(st, profile, m)
		if ok {
			if len(tried) > 0 {
				note("model %s not available for %s; using %s", strings.Join(tried, ", "), profile, m)
			}
			return m
		}
		tried = append(tried, m+" ("+why+")")
	}
	dieCode(exitModelUnavailable, "model unavailable: no model in [%s] is available for %s: %s",
		strings.Join(candidates, ", "), profile, strings.Join(tried, "; "))
	return ""
}

// modelAvailable runs the profile's model check, unless a recent one said yes.
func modelAvailable(st settings, profile, model string) (bool, string) {
	if st.Model == nil || len(st.Model.Check) == 0 {
		return true, "not checked"
	}
	key := profile + "\x00" + model
	cache := readModelCache()
	if at, ok := cache[key]; ok && time.Since(time.Unix(at, 0)) < st.Model.Cache {
		return true, "cached"
	}
	argv := make([]string, 0, len(st.Model.Check))
	for _, part := range st.Model.Check {
		argv = append(argv, strings.ReplaceAll(part, "{model}", model))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	env := inheritedEnv()
	for k, v := range st.Env {
		env[k] = v
	}
	env["AIS_MODEL"] = model
	// The check is not part of any session; a harness started by it must not
	// report itself as this one.
	delete(env, "AIS_SESSION")
	cmd.Env = envList(env)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return false, "check timed out"
		}
		return false, fmt.Sprintf("check failed: %v", err)
	}
	cache[key] = time.Now().Unix()
	writeModelCache(cache)
	return true, "checked"
}

func modelCachePath() string { return filepath.Join(aisHome, "model-checks.json") }

func readModelCache() map[string]int64 {
	out := map[string]int64{}
	data, err := os.ReadFile(modelCachePath())
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

// writeModelCache is best effort: losing it only costs another check.
func writeModelCache(m map[string]int64) {
	data, err := json.Marshal(m)
	if err != nil {
		return
	}
	tmp := modelCachePath() + ".tmp"
	if os.WriteFile(tmp, data, 0o644) == nil {
		_ = os.Rename(tmp, modelCachePath())
	}
}

// resolveModel decides the model of a new run: the one asked for (checked,
// with its fallbacks), else inherited (the conversation it continues used it;
// not checked again). Returns what ran and what was asked for.
func resolveModel(a runArgs, st settings, profile, inheritedModel, inheritedRequested string) (model, requested string) {
	if a.Model == "" {
		return inheritedModel, inheritedRequested
	}
	return chooseModel(st, profile, a.Model, a.ModelFallback), a.Model
}
