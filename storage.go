package main

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

var (
	storageClient *s3.Client
	storageBucket string
)

// initStorage builds an S3 client from the STORAGE_* env vars injected by kloudrun
// when a storage bucket is attached to the service. No-op if storage isn't attached.
//
// The kloudrun bucket is S3-compatible (MinIO), so the standard AWS SDK works as-is:
// point BaseEndpoint at STORAGE_ENDPOINT and use path-style addressing.
func initStorage() {
	endpoint := os.Getenv("STORAGE_ENDPOINT")
	storageBucket = os.Getenv("STORAGE_BUCKET")
	if endpoint == "" || storageBucket == "" {
		slog.Info("no STORAGE_* config, object storage disabled")
		return
	}

	region := os.Getenv("STORAGE_REGION")
	if region == "" {
		region = "us-east-1"
	}

	storageClient = s3.New(s3.Options{
		Region: region,
		Credentials: credentials.NewStaticCredentialsProvider(
			os.Getenv("STORAGE_ACCESS_KEY"), os.Getenv("STORAGE_SECRET_KEY"), ""),
		BaseEndpoint: aws.String(endpoint),
		UsePathStyle: true, // required for MinIO / non-AWS S3 endpoints
	})
	slog.Info("object storage enabled", "bucket", storageBucket)
}

// storageHandler handles /storage.
//
//	GET /storage           — list objects in the bucket
//	GET /storage?msg=foo   — store foo as a new object and confirm
//	GET /storage?key=NAME  — fetch and return an object's contents
func storageHandler(w http.ResponseWriter, r *http.Request) {
	if storageClient == nil {
		http.Error(w, `STORAGE_* not set — redeploy with "storage": "<name>"`, http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()

	if key := r.URL.Query().Get("key"); key != "" {
		out, err := storageClient.GetObject(ctx, &s3.GetObjectInput{
			Bucket: &storageBucket,
			Key:    &key,
		})
		if err != nil {
			http.Error(w, "get: "+err.Error(), http.StatusInternalServerError)
			return
		}
		defer out.Body.Close()
		if _, err := io.Copy(w, out.Body); err != nil {
			slog.Error("storage read failed", "key", key, "err", err)
		}
		return
	}

	if msg := r.URL.Query().Get("msg"); msg != "" {
		key := fmt.Sprintf("msg-%d.txt", time.Now().UnixNano())
		_, err := storageClient.PutObject(ctx, &s3.PutObjectInput{
			Bucket:      &storageBucket,
			Key:         &key,
			Body:        strings.NewReader(msg),
			ContentType: aws.String("text/plain"),
		})
		if err != nil {
			slog.Error("storage put failed", "err", err)
			http.Error(w, "put: "+err.Error(), http.StatusInternalServerError)
			return
		}
		slog.Debug("object stored", "key", key)
		fmt.Fprintf(w, "stored: %s (%d bytes) in bucket %s\n", key, len(msg), storageBucket)
		return
	}

	out, err := storageClient.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: &storageBucket})
	if err != nil {
		http.Error(w, "list: "+err.Error(), http.StatusInternalServerError)
		return
	}
	for _, o := range out.Contents {
		fmt.Fprintf(w, "%s  (%d bytes, %s)\n",
			aws.ToString(o.Key), aws.ToInt64(o.Size),
			aws.ToTime(o.LastModified).UTC().Format("2006-01-02 15:04:05 UTC"))
	}
	if len(out.Contents) == 0 {
		fmt.Fprintln(w, "(no objects yet — try /storage?msg=hello)")
	}
}
