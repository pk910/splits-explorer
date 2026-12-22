// Package rpc is a JSON-RPC 2.0 client for Ethereum nodes: batch requests, a
// rate limit per endpoint, several endpoints with priorities and weights,
// failover, and typed errors
// for the limits providers put on eth_getLogs. It uses net/http only.
//
// Endpoint URLs carry API keys. Nothing in this package logs a URL or puts
// one into an error; endpoints are named by their position in the
// configuration.
package rpc

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Endpoint is the URL of a JSON-RPC endpoint. It usually carries an API key,
// so it hides itself wherever a value may end up in a log, an error or a
// marshalled document; only URL returns it.
type Endpoint string

const redacted = "[redacted]"

// URL returns the endpoint's URL.
func (e Endpoint) URL() string { return string(e) }

// String hides the URL.
func (e Endpoint) String() string { return redacted }

// GoString hides the URL from %#v.
func (e Endpoint) GoString() string { return redacted }

// MarshalText hides the URL from JSON and YAML encoders.
func (e Endpoint) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// EndpointConfig is one endpoint of a chain with its place among the others.
type EndpointConfig struct {
	URL Endpoint `yaml:"url"`
	// Priority groups the endpoints: a request goes to the lowest priority
	// that has an endpoint available. Zero means 1.
	Priority int `yaml:"priority"`
	// Weight is the endpoint's share of the requests among the available
	// endpoints of its priority: one of weight 3 gets three times the
	// requests of one of weight 1. Zero means 1.
	Weight int `yaml:"weight"`
}

// ParseEndpoints reads the endpoints of a chain from one line: priority
// groups separated by ";", the first group being priority 1, endpoints of a
// group separated by ",", and an optional weight as "N*" in front of a URL:
//
//	http://own-node;2*https://one.example/key,https://two.example/key
//
// Its errors never contain a URL.
func ParseEndpoints(line string) ([]EndpointConfig, error) {
	out := make([]EndpointConfig, 0, 4)
	priority := 0

	for _, group := range strings.Split(line, ";") {
		if strings.TrimSpace(group) == "" {
			continue
		}

		priority++

		for _, part := range strings.Split(group, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}

			entry := EndpointConfig{Priority: priority, Weight: 1}

			if count, rest, found := strings.Cut(part, "*"); found {
				weight, err := strconv.Atoi(strings.TrimSpace(count))
				if err != nil || weight < 1 {
					return nil, fmt.Errorf("rpc: endpoint %d: the weight before \"*\" is not a positive number",
						len(out))
				}

				entry.Weight, part = weight, strings.TrimSpace(rest)
			}

			entry.URL = Endpoint(part)
			out = append(out, entry)
		}
	}

	return out, nil
}

// Single returns the configuration of one endpoint.
func Single(url string) []EndpointConfig {
	return []EndpointConfig{{URL: Endpoint(url)}}
}

// Config configures the client of one chain. The YAML names follow the
// chain section of the indexer configuration.
type Config struct {
	// Endpoints are the chain's endpoints. Among the available ones of the
	// lowest priority the requests go round by weight.
	Endpoints []EndpointConfig `yaml:"rpc"`
	// RequestsPerSecond bounds the calls sent to each endpoint; a batch
	// counts as one call per element. Zero means 10; a negative value
	// disables the limit.
	RequestsPerSecond float64 `yaml:"requestsPerSecond"`
	// Timeout bounds one HTTP request. Zero means 30 seconds.
	Timeout time.Duration `yaml:"timeout"`
	// MaxAttempts is how often a request is tried on every endpoint before
	// it fails. Zero means 5.
	MaxAttempts int `yaml:"maxAttempts"`
	// MaxBatchSize is the largest number of calls sent in one HTTP request.
	// Zero means 100.
	MaxBatchSize int `yaml:"maxBatchSize"`
}

const (
	defaultRequestsPerSecond = 10
	defaultTimeout           = 30 * time.Second
	defaultMaxAttempts       = 5
	defaultMaxBatchSize      = 100
)

// Validate checks the configuration. Its errors never contain a URL.
func (c *Config) Validate() error {
	if len(c.Endpoints) == 0 {
		return errors.New("rpc: no endpoint configured")
	}

	for i, endpoint := range c.Endpoints {
		parsed, err := url.Parse(endpoint.URL.URL())
		if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
			return fmt.Errorf("rpc: endpoint %d is not an http(s) URL", i)
		}

		if endpoint.Priority < 0 || endpoint.Weight < 0 {
			return fmt.Errorf("rpc: endpoint %d: priority and weight must not be negative", i)
		}
	}

	if c.Timeout < 0 || c.MaxAttempts < 0 || c.MaxBatchSize < 0 {
		return errors.New("rpc: timeout, maxAttempts and maxBatchSize must not be negative")
	}

	return nil
}

// withDefaults returns a copy with the zero values replaced.
func (c *Config) withDefaults() Config {
	out := *c
	out.Endpoints = append([]EndpointConfig(nil), c.Endpoints...)

	for i := range out.Endpoints {
		if out.Endpoints[i].Priority == 0 {
			out.Endpoints[i].Priority = 1
		}

		if out.Endpoints[i].Weight == 0 {
			out.Endpoints[i].Weight = 1
		}
	}

	if out.RequestsPerSecond == 0 {
		out.RequestsPerSecond = defaultRequestsPerSecond
	}

	if out.Timeout == 0 {
		out.Timeout = defaultTimeout
	}

	if out.MaxAttempts == 0 {
		out.MaxAttempts = defaultMaxAttempts
	}

	if out.MaxBatchSize == 0 {
		out.MaxBatchSize = defaultMaxBatchSize
	}

	return out
}
