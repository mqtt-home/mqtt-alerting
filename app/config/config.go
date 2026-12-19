package config

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/philipparndt/go-logger"
	"github.com/philipparndt/mqtt-gateway/config"
)

var cfg Config

type Config struct {
	MQTT       config.MQTTConfig `json:"mqtt"`
	Prometheus PrometheusConfig  `json:"prometheus,omitempty"`
	Mail       MailConfig        `json:"mail"`
	Web        WebConfig         `json:"web"`
	LogLevel   string            `json:"loglevel,omitempty"`
}

// MailConfig holds the SMTP account and the alert rules.
// Secrets come in as ${ENV_VAR} placeholders and are substituted by
// config.ReplaceEnvVariables before unmarshalling.
type MailConfig struct {
	SMTP SMTPConfig `json:"smtp"`
	// SubjectPrefix is prepended to every subject, e.g. "[smarthome]".
	SubjectPrefix string `json:"subject_prefix,omitempty"`
	// UIURL is linked from the mails ("open dashboard"). Optional.
	UIURL string `json:"ui_url,omitempty"`
	// PlainText sends text-only mails instead of HTML with a text fallback.
	PlainText bool `json:"plain_text,omitempty"`
	// BatchSeconds is how long alerts are collected before one mail goes out,
	// so a broker restart produces one mail instead of twenty. Defaults to 30.
	BatchSeconds int `json:"batch_seconds,omitempty"`
	// MaxMailsPerHour delays (never drops) mails beyond this budget. Defaults to 12.
	MaxMailsPerHour int          `json:"max_mails_per_hour,omitempty"`
	Rules           []RuleConfig `json:"rules"`
}

// PrometheusConfig is where rules of type "promql" send their queries.
type PrometheusConfig struct {
	// URL of the Prometheus (or compatible) server, without /api/v1.
	URL string `json:"url,omitempty"`
	// Interval between evaluations. Defaults to 1m.
	Interval Duration `json:"interval,omitempty"`
	// Timeout of a single query. Defaults to 10s.
	Timeout Duration `json:"timeout,omitempty"`
}

type SMTPConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	// To accepts one address or a comma separated list.
	To string `json:"to"`
}

// Rule types.
const (
	RuleState   = "state"
	RuleCount   = "count"
	RuleSilence = "silence"
	RulePromQL  = "promql"
)

// RuleConfig is one monitoring rule. A rule is evaluated separately for every
// concrete topic its filters match, so a single wildcard rule covers a fleet.
type RuleConfig struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Title is the human readable headline of an alert. Placeholders:
	// {device} - the part of the topic the filter's wildcards matched
	//            ("+/+/bridge/state" on "haus/shelly/bridge/state" -> "haus/shelly")
	// {topic}, {value}, {rule}
	// Defaults to "{device}".
	Title string `json:"title,omitempty"`
	// ResolvedTitle is the headline once the alert is over ("{device} is back
	// online"). Same placeholders. Defaults to "{device}: back to normal".
	ResolvedTitle string `json:"resolved_title,omitempty"`
	// Type is "state" (condition holds for `for`), "count" (condition matched
	// `count` times within `within`), "silence" (no message for `for`) or
	// "promql" (a Prometheus query returns series for `for`).
	Type string `json:"type"`
	// Query is the PromQL expression of a "promql" rule. It has to contain its
	// own threshold ("... > 85"): every series it returns is one alert, its
	// labels are available in the title as {label_name}, its sample as {value}.
	Query string `json:"query,omitempty"`
	// Watch is the population of a "promql" rule: the same selection as Query
	// but without the threshold, so it returns every series the rule looks at.
	// A query with a threshold returns nothing while all is well, which looks
	// exactly like a rule on a metric that no longer exists. With Watch set,
	// the overview shows how many series the rule covers, and the built-in
	// alert "promql-rule-blind" fires when that number drops to zero.
	Watch string `json:"watch,omitempty"`
	// Topics are MQTT filters, wildcards allowed. Exclude uses the same syntax.
	Topics  []string `json:"topics"`
	Exclude []string `json:"exclude,omitempty"`

	Condition *ConditionConfig `json:"condition,omitempty"`

	// Group makes a silence rule watch each filter as a whole: it fires when
	// nothing at all arrived under "wolf-cwl/#", instead of tracking every
	// topic below it on its own. Only valid for type "silence".
	Group bool `json:"group,omitempty"`

	// Active limits when a state rule may start: time windows of the day in
	// local time, "09:30-17:00" (one that ends before it starts runs over
	// midnight). Outside of them the condition does not count and a pending
	// alert is dropped; "for" starts when a window opens. An alert that
	// already fired stays until the condition clears. Only valid for type
	// "state".
	Active []string `json:"active,omitempty"`
	// ActiveField reads those windows from the message itself, so the rule
	// follows a time programme that is changed on the device: a dot path to a
	// list of {"start": "09:30", "end": "17:00"}, or to an object with such a
	// list per weekday ("monday" ... "sunday"). While a message carries no
	// readable schedule there, Active applies (or, without it, any time).
	ActiveField string `json:"active_field,omitempty"`
	// ActiveDates limits a state rule to parts of the year, every year:
	// "11-01..02-29" (month-day, both days included; one that ends before it
	// starts runs over New Year). Outside of them the rule behaves as outside
	// of its Active windows. Only valid for type "state".
	ActiveDates []string `json:"active_dates,omitempty"`

	// QuietPending keeps a state or promql rule out of the list of alerts
	// while it is only pending. For rules whose "for" is a deadline rather
	// than a debounce: the hot water is below 40 °C every morning when the
	// charge window opens, and that is no warning until the time is up.
	QuietPending bool `json:"quiet_pending,omitempty"`

	For    Duration `json:"for,omitempty"`
	Count  int      `json:"count,omitempty"`
	Within Duration `json:"within,omitempty"`

	// Repeat re-sends a still-firing alert at this interval. Zero: never.
	Repeat Duration `json:"repeat,omitempty"`
	// Recovery controls the "resolved" mail. Defaults to true.
	Recovery *bool `json:"recovery,omitempty"`
}

// ConditionConfig tests the payload, or one field of a JSON payload. All
// operators that are set must hold.
type ConditionConfig struct {
	// Field is a dot path into a JSON payload ("state", "battery.level").
	// Empty: the raw payload is the value.
	Field     string   `json:"field,omitempty"`
	Equals    *string  `json:"equals,omitempty"`
	NotEquals *string  `json:"not_equals,omitempty"`
	Regex     string   `json:"regex,omitempty"`
	LT        *float64 `json:"lt,omitempty"`
	GT        *float64 `json:"gt,omitempty"`
}

// Duration is a time.Duration that reads "5m" / "24h" from JSON.
type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("duration must be a string like \"5m\": %w", err)
	}
	if s == "" {
		*d = 0
		return nil
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

func (d Duration) Std() time.Duration { return time.Duration(d) }

type WebConfig struct {
	Enabled bool `json:"enabled"`
	Port    int  `json:"port"`
	// LivenessGraceSeconds is how long the bridge may stay unhealthy before
	// /api/livez starts failing. Defaults to 240.
	LivenessGraceSeconds int `json:"liveness_grace_seconds,omitempty"`
}

func LoadConfig(file string) (Config, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		logger.Error("Error reading config file", "error", err)
		return Config{}, err
	}

	data = config.ReplaceEnvVariables(data)

	err = json.Unmarshal(data, &cfg)
	if err != nil {
		logger.Error("Unmarshaling JSON", "error", err)
		return Config{}, err
	}

	// Defaults
	if cfg.LogLevel == "" {
		cfg.LogLevel = "info"
	}
	if cfg.Mail.BatchSeconds == 0 {
		cfg.Mail.BatchSeconds = 30
	}
	if cfg.Mail.MaxMailsPerHour == 0 {
		cfg.Mail.MaxMailsPerHour = 12
	}
	if cfg.Mail.SMTP.Port == 0 {
		cfg.Mail.SMTP.Port = 587
	}
	if cfg.Web.Port == 0 {
		cfg.Web.Port = 8080
	}
	if cfg.Prometheus.Interval == 0 {
		cfg.Prometheus.Interval = Duration(time.Minute)
	}
	if cfg.Prometheus.Timeout == 0 {
		cfg.Prometheus.Timeout = Duration(10 * time.Second)
	}

	return cfg, nil
}

func Get() Config {
	return cfg
}
