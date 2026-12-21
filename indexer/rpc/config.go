// Package rpc is a JSON-RPC 2.0 client for Ethereum nodes: batch requests, a
// rate limit per endpoint, several endpoints with failover, and typed errors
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

// Config configures the client of one chain. The YAML names follow the
// chain section of the indexer configuration (indexer-v1.md 8).
type Config struct {
	// Endpoints are tried in this order; the first is preferred.
	Endpoints []Endpoint `yaml:"rpc"`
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
		parsed, err := url.Parse(endpoint.URL())
		if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
			return fmt.Errorf("rpc: endpoint %d is not an http(s) URL", i)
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
	out.Endpoints = append([]Endpoint(nil), c.Endpoints...)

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
