package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// RemoveImageRequest is image.remove: the exam's built image to take away, by the name image.inspect takes (cbe-exam/EXAM:BUILD).
type RemoveImageRequest struct {
	Name string `json:"name"`
}

// RemoveBuiltImage is image.remove. It takes away the image the runner built for an exam, and nothing else: a name that is not an
// exam's built image is refused, and so is an image of that name that was not built for that exam (as image.inspect does not approve it).
// An image that is not there is not an error. One a container still uses is not removed, and the runtime says so.
func (s *Service) RemoveBuiltImage(ctx context.Context, name string) error {
	match := builtNamePattern.FindStringSubmatch(name)
	if match == nil {
		return badRequest("name must be an exam's built image: cbe-exam/EXAM:BUILD")
	}
	exam, build := match[1], match[2]
	reference := BuiltReference(exam, build)
	info, err := s.rt.ImageInspect(ctx, reference)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Labels[LabelBuildExam] != exam || info.Labels[LabelBuildHash] != build {
		return fmt.Errorf("%w: %s was not built for that exam", ErrNotApproved, name)
	}
	if err := s.rt.ImageRemove(ctx, reference); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	s.logger.Info("exam image removed", "exam", exam, "build", build)
	return nil
}

func (a *runnerAPI) removeImage(w http.ResponseWriter, r *http.Request) {
	var req RemoveImageRequest
	if !decodeStrict(http.MaxBytesReader(w, r.Body, maxJSONBody), &req) {
		a.fail(w, "image.remove", badRequest("the request is not the JSON image.remove takes (name)"))
		return
	}
	err := a.svc.RemoveBuiltImage(r.Context(), req.Name)
	a.reply(w, "image.remove", http.StatusOK, map[string]bool{"removed": true}, err)
}

// RemoveImage is image.remove: an exam's built image, by its name (cbe-exam/EXAM:BUILD).
func (c *Client) RemoveImage(ctx context.Context, name string) error {
	return c.json(ctx, http.MethodPost, "/v1/images/remove", RemoveImageRequest{Name: name}, nil)
}
