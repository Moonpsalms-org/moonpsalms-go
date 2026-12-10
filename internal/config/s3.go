package config

import (
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type S3 struct {
	Endpoint, Region, Bucket, AccessKeyID, SecretAccessKey string
	UsePathStyle                                           bool
}

// LoadS3 validates required S3-compatible object storage settings. Credentials
// are read only from the process environment, never from AWS profile files.
func LoadS3() (S3, error) {
	c := S3{
		Endpoint:        strings.TrimSpace(os.Getenv("S3_ENDPOINT")),
		Region:          strings.TrimSpace(os.Getenv("S3_REGION")),
		Bucket:          strings.TrimSpace(os.Getenv("S3_BUCKET")),
		AccessKeyID:     strings.TrimSpace(os.Getenv("S3_ACCESS_KEY_ID")),
		SecretAccessKey: os.Getenv("S3_SECRET_ACCESS_KEY"),
	}
	if c.Region == "" {
		c.Region = "auto"
	}
	if c.Endpoint == "" || c.Bucket == "" || c.AccessKeyID == "" || strings.TrimSpace(c.SecretAccessKey) == "" {
		return S3{}, errors.New("S3_ENDPOINT, S3_BUCKET, S3_ACCESS_KEY_ID and S3_SECRET_ACCESS_KEY are required")
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(c.Endpoint, "#\\ \t\r\n") {
		return S3{}, errors.New("S3_ENDPOINT must be an http/https URL without credentials, query or fragment")
	}
	if strings.HasSuffix(u.Host, ":") {
		return S3{}, errors.New("S3_ENDPOINT has an invalid port")
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return S3{}, errors.New("S3_ENDPOINT has an invalid port")
		}
	}
	if strings.ContainsAny(c.Bucket, "/\\ \t\r\n\x00") {
		return S3{}, errors.New("S3_BUCKET must be a bucket name")
	}
	switch strings.TrimSpace(os.Getenv("S3_USE_PATH_STYLE")) {
	case "", "false":
	case "true":
		c.UsePathStyle = true
	default:
		return S3{}, errors.New("S3_USE_PATH_STYLE must be true or false")
	}
	c.Endpoint = strings.TrimRight(c.Endpoint, "/")
	return c, nil
}
