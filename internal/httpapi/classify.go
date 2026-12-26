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
	// batch instead (classifyAsk).
	classifyRetry = 10 * time.Minute
	classifyIdle  = 2 * time.Minute
	// classifyAsk is how often a classifier that does not answer is asked
	// again: started together with the server, it needs some seconds.
	classifyAsk = 20 * time.Second
	// classifyTimeout bounds one request (a cold start loads the model).
	classifyTimeout = 90 * time.Second
	// maxClassifierReply bounds the classifier's answer.
	maxClassifierReply = 64 << 10
)

var classifierTagRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// errClassifierDown: the classifier could not be reached (stop the batch).
var errClassifierDown = errors.New("classifier unreachable")

// errClassifierOld: the classifier container is an image from before M139.
var errClassifierOld = errors.New("the classifier is an old version: rebuild its image (docker compose --profile ai build classifier)")

// retiredModels are classifiers whose tags are not used any more: this one
// always gave the closest of 44 names, and four in ten were wrong (M139).
var retiredModels = map[string]bool{"siglip-base-p16-224-int8": true}

// What the worker found when it last asked for the classifier.
const (
	classifierUnknown int32 = iota // not asked yet
	classifierReady
	classifierDown
	classifierOld
)

// kickClassify wakes the classification worker without waiting.
func (s *Server) kickClassify() {
	select {
	case s.classifyKick <- struct{}{}:
	default:
	}
}

// analysis is what GET /me/tags says about the classifier: whether there is
// one (a configured one that does not answer is not there: compose.yaml
// always names it) and whether it is an old image whose tags are not used.
func (s *Server) analysis() map[string]any {
	state := s.classifierState.Load()
	return map[string]any{"available": s.classifierURL != "" && state != classifierDown, "outdated": state == classifierOld, "pending": 0}
}

// adoptClassifier asks the classifier for its model. With another model
// than the one that analyzed the photos so far, they are analyzed again.
func (s *Server) adoptClassifier(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, classifyTimeout)
	defer cancel()
	model, err := s.classifierHealth(ctx)
	switch {
	case err != nil:
		s.classifierModel = ""
		if s.classifierState.Swap(classifierDown) != classifierDown {
			log.Printf("classify: no classifier: %v (asked again every %v)", err, classifyAsk)
		}
		return fmt.Errorf("%w: %w", errClassifierDown, err)
	case retiredModels[model]:
		s.classifierModel = ""
		if s.classifierState.Swap(classifierOld) != classifierOld {
			log.Printf("classify: %v", errClassifierOld)
		}
		return errClassifierOld
	case model != s.classifierModel:
		n, err := s.aiTags.UseModel(ctx, model)
		if err != nil {
			return err
		}
		if n > 0 {
			log.Printf("classify: %d photos are analyzed again with %s", n, model)
		}
		s.classifierModel = model
	}
	s.classifierState.Store(classifierReady)
	return nil
}

func (s *Server) classifierHealth(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.classifierURL+"/healthz", nil)
	if err != nil {
		return "", err
	}
	res, err := s.classifierClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxClassifierReply))
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("classifier: %s", res.Status)
	}
	var reply struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return "", fmt.Errorf("classifier reply: %w", err)
	}
	if reply.Model == "" || len(reply.Model) > 64 {
		return "", errors.New("classifier reply: bad model")
	}
	return reply.Model, nil
}

// RunClassify runs the classification worker until ctx ends. It returns at
// once when no classifier is configured.
func (s *Server) RunClassify(ctx context.Context) {
	if s.classifierURL == "" || s.aiTags == nil {
		return
	}
	for {
		// Each time, also when nothing is pending: the image may have been
		// rebuilt, or stopped.
		err := s.adoptClassifier(ctx)
		for err == nil {
			var n int
			if n, err = s.ProcessClassify(ctx); err == nil && n < classifyBatch {
				break
			}
		}
		if err != nil && ctx.Err() == nil && !errors.Is(err, errClassifierDown) && !errors.Is(err, errClassifierOld) {
			log.Printf("classify: %v", err)
		}
		wait := classifyIdle
		if errors.Is(err, errClassifierDown) {
			wait = classifyAsk
		}
		select {
		case <-ctx.Done():
			return
		case <-s.classifyKick:
		case <-time.After(wait):
		}
	}
}

// ProcessClassify classifies one batch of pending originals and returns
// how many it settled.
func (s *Server) ProcessClassify(ctx context.Context) (int, error) {
	if s.classifierModel == "" {
		if err := s.adoptClassifier(ctx); err != nil {
			return 0, err
		}
	}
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
			if err := s.aiTags.SetAnalysis(context.WithoutCancel(ctx), sha, s.classifierModel, nil, true); err != nil {
				return done, err
			}
			done++
			continue
		}
		model, tags, status, err := s.callClassifier(ctx, data)
		switch {
		case err == nil && model != s.classifierModel:
			// Rebuilt while the batch ran: asked for its model first.
			s.classifierModel = ""
			return done, nil
		case err == nil:
			err = s.aiTags.SetAnalysis(context.WithoutCancel(ctx), sha, model, tags, false)
		case status == http.StatusUnprocessableEntity:
			err = s.aiTags.SetAnalysis(context.WithoutCancel(ctx), sha, s.classifierModel, nil, true)
		case errors.Is(err, errClassifierDown):
			s.classifierState.Store(classifierDown)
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
