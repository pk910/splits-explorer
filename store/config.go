package store

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Store types.
const (
	TypeFS = "fs"
	TypeS3 = "s3"
)

// Names of the variables read from the environment or an env file.
const (
	EnvEndpoint  = "S3_ENDPOINT"
	EnvRegion    = "S3_REGION"
	EnvBucket    = "S3_BUCKET"
	EnvAccessKey = "S3_ACCESS_KEY"
	EnvSecretKey = "S3_SECRET_KEY"
)

// Config selects and configures a store.
//
// Secrets never live in this structure's source file: they come from the two
// key files, from an env file, or from the process environment, in that
// order of precedence.
type Config struct {
	Type string `yaml:"type"`

	// Path is the root directory of an fs store.
	Path string `yaml:"path"`

	// S3 settings. Endpoint, Region and Bucket may be left empty if the env
	// file or the environment provide S3_ENDPOINT, S3_REGION and S3_BUCKET.
	Endpoint string `yaml:"endpoint"`
	Region   string `yaml:"region"`
	Bucket   string `yaml:"bucket"`
	// Prefix is put in front of every key, for example "run-01/".
	Prefix string `yaml:"prefix"`
	// PathStyle addresses the bucket as endpoint/bucket/key instead of
	// bucket.endpoint/key.
	PathStyle bool `yaml:"pathStyle"`

	AccessKeyFile string `yaml:"accessKeyFile"`
	SecretKeyFile string `yaml:"secretKeyFile"`
	// EnvFile is a file of KEY=value lines holding any of the S3_* variables.
	EnvFile string `yaml:"envFile"`

	// WritesPerSecond and ReadsPerSecond bound the request rate of the s3
	// backend across all callers. Zero means the default; negative means
	// unlimited.
	WritesPerSecond float64 `yaml:"writesPerSecond"`
	ReadsPerSecond  float64 `yaml:"readsPerSecond"`
	// ConditionalWrites sends If-Match on conditional puts. Off by default
	// because not every S3-compatible store implements it.
	ConditionalWrites bool `yaml:"conditionalWrites"`
}

// Default request rates of the s3 backend. OVHcloud allows 300 PUT/s and
// 900 GET/s per bucket (architecture.md 8.4).
const (
	DefaultWritesPerSecond = 200
	DefaultReadsPerSecond  = 600
)

// S3 resolves the s3 settings and credentials of the configuration.
func (c *Config) S3() (*S3Config, error) {
	env := make(map[string]string, 5)

	if c.EnvFile != "" {
		loaded, err := readEnvFile(c.EnvFile)
		if err != nil {
			return nil, err
		}

		env = loaded
	}

	lookup := func(name string) string {
		if value, ok := env[name]; ok && value != "" {
			return value
		}

		return os.Getenv(name)
	}

	out := &S3Config{
		Endpoint:          firstNonEmpty(c.Endpoint, lookup(EnvEndpoint)),
		Region:            firstNonEmpty(c.Region, lookup(EnvRegion)),
		Bucket:            firstNonEmpty(c.Bucket, lookup(EnvBucket)),
		Prefix:            c.Prefix,
		PathStyle:         c.PathStyle,
		AccessKey:         lookup(EnvAccessKey),
		SecretKey:         lookup(EnvSecretKey),
		WritesPerSecond:   c.WritesPerSecond,
		ReadsPerSecond:    c.ReadsPerSecond,
		ConditionalWrites: c.ConditionalWrites,
	}

	if c.AccessKeyFile != "" {
		value, err := readSecretFile(c.AccessKeyFile)
		if err != nil {
			return nil, err
		}

		out.AccessKey = value
	}

	if c.SecretKeyFile != "" {
		value, err := readSecretFile(c.SecretKeyFile)
		if err != nil {
			return nil, err
		}

		out.SecretKey = value
	}

	if out.WritesPerSecond == 0 {
		out.WritesPerSecond = DefaultWritesPerSecond
	}

	if out.ReadsPerSecond == 0 {
		out.ReadsPerSecond = DefaultReadsPerSecond
	}

	return out, out.Validate()
}

// Validate checks that everything an s3 store needs is present. Its errors
// name the missing setting, never a value.
func (c *S3Config) Validate() error {
	var missing []string

	if c.Endpoint == "" {
		missing = append(missing, "endpoint")
	}

	if c.Region == "" {
		missing = append(missing, "region")
	}

	if c.Bucket == "" {
		missing = append(missing, "bucket")
	}

	if c.AccessKey == "" {
		missing = append(missing, "access key")
	}

	if c.SecretKey == "" {
		missing = append(missing, "secret key")
	}

	if len(missing) > 0 {
		return fmt.Errorf("store: s3 configuration lacks: %s", strings.Join(missing, ", "))
	}

	if c.Prefix != "" && !strings.HasSuffix(c.Prefix, "/") {
		return errors.New("store: s3 prefix must end with a slash")
	}

	return nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}

	return ""
}

func readSecretFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("store: read key file: %w", err)
	}

	return strings.TrimSpace(string(data)), nil
}

// readEnvFile parses KEY=value lines. Blank lines and lines starting with #
// are skipped, an "export " prefix and one pair of surrounding quotes are
// removed. Errors never quote file content.
func readEnvFile(path string) (map[string]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("store: open env file: %w", err)
	}

	defer func() { _ = file.Close() }()

	out := make(map[string]string, 8)
	scanner := bufio.NewScanner(file)

	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}

		text = strings.TrimPrefix(text, "export ")

		name, value, ok := strings.Cut(text, "=")
		if !ok {
			return nil, fmt.Errorf("store: env file %s line %d: no '='", path, line)
		}

		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			first, last := value[0], value[len(value)-1]
			if (first == '"' || first == '\'') && first == last {
				value = value[1 : len(value)-1]
			}
		}

		out[strings.TrimSpace(name)] = value
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("store: read env file: %w", err)
	}

	return out, nil
}
