package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/aaaicu/withalbum/internal/meta"
)

// The classification worker (M122) sends the standard preview of each
// original some account may be shown tags of (meta.AITags.PendingAnalysis:
// consent is checked before anything is sent) to the optional classifier
// container (classifier/, WITHALBUM_CLASSIFIER_URL; Docker "internal"
// network, no route out) and stores the tags it answers. Without a URL the
// worker does not run. One photo at a time, low priority: a pause between
// photos, and a longer wait while the classifier is unreachable.

const (
	classifyBatch = 16
	classifyPause = 150 * time.Millisecond
	// classifyRetry: how long an original waits after the classifier
	// failed on it (busy, restarting); unreachable classifiers stop the
	// batch for classifyIdle instead.
	classifyRetry = 10 * time.Minute
	classifyIdle  = 2 * time.Minute
	// classifyTimeout bounds one request (a cold start loads the model).
	classifyTimeout = 90 * time.Second
	// maxClassifierReply bounds the classifier's answer.
	maxClassifierReply = 64 << 10
)

var classifierTagRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// errClassifierDown: the classifier could not be reached (stop the batch).
var errClassifierDown = errors.New("classifier unreachable")

// kickClassify wakes the classification worker without waiting.
func (s *Server) kickClassify() {
	select {
	case s.classifyKick <- struct{}{}:
	default:
	}
}

// ClassifierEnabled reports whether a classifier URL is configured.
func (s *Server) ClassifierEnabled() bool { return s.classifierURL != "" }

// RunClassify runs the classification worker until ctx ends. It returns at
// once when no classifier is configured.
func (s *Server) RunClassify(ctx context.Context) {
	if s.classifierURL == "" || s.aiTags == nil {
		return
	}
	t := time.NewTicker(classifyIdle)
	defer t.Stop()
	for {
		for {
			n, err := s.ProcessClassify(ctx)
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, errClassifierDown) {
				log.Printf("classify: %v", err)
			}
			if err != nil || n < classifyBatch {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.classifyKick:
		case <-t.C:
		}
	}
}

// ProcessClassify classifies one batch of pending originals and returns
// how many it settled.
func (s *Server) ProcessClassify(ctx context.Context) (int, error) {
	shas, err := s.aiTags.PendingAnalysis(ctx, classifyBatch)
	if err != nil || len(shas) == 0 {
		return 0, err
	}
	done := 0
	for _, sha := range shas {
		if err := ctx.Err(); err != nil {
			return done, err
		}
		if err := s.vol.Check(); err != nil {
			return done, err
		}
		var data []byte
		err := s.blobs.EnsurePreview(ctx, sha)
		if err == nil {
			data, err = os.ReadFile(s.blobs.PreviewPath(sha))
		}
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		if err != nil {
			if s.vol.Check() != nil {
				return done, err
			}
			// No preview file: nothing to classify.
			if err := s.aiTags.SetAnalysis(context.WithoutCancel(ctx), sha, "", nil, true); err != nil {
				return done, err
			}
			done++
			continue
		}
		model, tags, status, err := s.callClassifier(ctx, data)
		switch {
		case err == nil:
			err = s.aiTags.SetAnalysis(context.WithoutCancel(ctx), sha, model, tags, false)
		case status == http.StatusUnprocessableEntity:
			err = s.aiTags.SetAnalysis(context.WithoutCancel(ctx), sha, "", nil, true)
		case errors.Is(err, errClassifierDown):
			return done, err
		default:
			log.Printf("classify: %s: %v", sha, err)
			err = s.aiTags.DelayAnalysis(context.WithoutCancel(ctx), sha, time.Now().Add(classifyRetry))
		}
		if err != nil {
			return done, err
		}
		done++
		select {
		case <-ctx.Done():
			return done, ctx.Err()
		case <-time.After(classifyPause):
		}
	}
	return done, nil
}

// callClassifier POSTs a preview to the classifier and returns its model
// name and tags. status is the HTTP status when the classifier answered.
func (s *Server) callClassifier(ctx context.Context, jpeg []byte) (string, []meta.AITag, int, error) {
	ctx, cancel := context.WithTimeout(ctx, classifyTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.classifierURL+"/v1/classify", bytes.NewReader(jpeg))
	if err != nil {
		return "", nil, 0, err
	}
	req.Header.Set("Content-Type", "image/jpeg")
	res, err := s.classifierClient.Do(req)
	if err != nil {
		return "", nil, 0, fmt.Errorf("%w: %w", errClassifierDown, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxClassifierReply))
	if err != nil {
		return "", nil, res.StatusCode, err
	}
	if res.StatusCode != http.StatusOK {
		return "", nil, res.StatusCode, fmt.Errorf("classifier: %s", res.Status)
	}
	var reply struct {
		Model string `json:"model"`
		Tags  []struct {
			Tag        string  `json:"tag"`
			Confidence float64 `json:"confidence"`
		} `json:"tags"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return "", nil, res.StatusCode, fmt.Errorf("classifier reply: %w", err)
	}
	if reply.Model == "" || len(reply.Model) > 64 || len(reply.Tags) > 8 {
		return "", nil, res.StatusCode, errors.New("classifier reply: bad model or too many tags")
	}
	tags := make([]meta.AITag, 0, len(reply.Tags))
	for _, t := range reply.Tags {
		if !classifierTagRE.MatchString(t.Tag) || t.Confidence < 0 || t.Confidence > 1 {
			return "", nil, res.StatusCode, fmt.Errorf("classifier reply: tag %q", t.Tag)
		}
		tags = append(tags, meta.AITag{Tag: t.Tag, Confidence: t.Confidence})
	}
	return reply.Model, tags, res.StatusCode, nil
}
