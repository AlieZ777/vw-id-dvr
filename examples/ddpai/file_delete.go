package ddpai

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"strconv"
)

// A stable local row identifier, not a recorder filename, credential, or authorization token.
// The server requires the exact row both before and after a fresh authorized catalogue read.
func fileEntryID(category int, name, stamp string, size int64, cam int) string {
	h := fnv.New64a()
	fmt.Fprintf(h, "%d\x00%s\x00%s\x00%d\x00%d", category, name, stamp, size, cam)
	return strconv.FormatUint(h.Sum64()&((1<<63)-1), 10)
}

type fileDeleteTarget struct {
	name  string
	entry string
	stamp string
	size  int64
	cam   int
}

var ErrFileDeleteUnavailable = errors.New("没有可确认的文件删除权限")

func (l *LiveSession) findDeleteTarget(category int, entry string, cam int) (fileDeleteTarget, bool) {
	var result fileDeleteTarget
	seen := 0
	if category == 7 {
		l.features.photos.Lock()
		defer l.features.photos.Unlock()
		for _, p := range l.features.album {
			if p.Entry != entry {
				continue
			}
			seen++
			if p.CanDelete && p.Camera == cam {
				result = fileDeleteTarget{p.Name, p.Entry, p.Time, p.Size, p.Camera}
			}
		}
	} else if category == 5 || category == 6 {
		l.recordings.mu.Lock()
		defer l.recordings.mu.Unlock()
		for _, r := range l.recordings.rows[category] {
			if r.Entry != entry {
				continue
			}
			seen++
			if r.CanDelete && r.Camera == cam {
				result = fileDeleteTarget{r.Name, r.Entry, r.Time, r.Size, r.Camera}
			}
		}
	}
	return result, seen == 1 && result.name != ""
}

// DeleteListedFile implements the exact file-name array used by RES_EVENT_DEL.
// No calls if identity, consent at the local adapter, or device capability is absent.
func (l *LiveSession) DeleteListedFile(ctx context.Context, category int, entry string, cam int) error {
	if cam < 0 || cam > 1 || ctx.Err() != nil || !l.control.live() {
		return ErrFileDeleteUnavailable
	}
	l.fileMutation.Lock()
	defer l.fileMutation.Unlock()
	original, ok := l.findDeleteTarget(category, entry, cam)
	if !ok {
		return ErrFileDeleteUnavailable
	}
	if category == 7 {
		if _, err := l.CameraPhotos(ctx, false); err != nil {
			return err
		}
	} else {
		if _, err := l.Recordings(ctx, category, false); err != nil {
			return err
		}
	}
	verified, ok := l.findDeleteTarget(category, entry, cam)
	if !ok || original != verified {
		return ErrFileDeleteUnavailable
	}
	if err := l.control.call(ctx, http.MethodPost, vcam+"APP_DeleteEvent", map[string][]string{"file": {verified.name}}, nil, true); err != nil {
		return err
	}
	if category == 7 {
		l.features.photos.Lock()
		delete(l.features.album, verified.name)
		l.features.photos.Unlock()
	} else {
		l.recordings.mu.Lock()
		delete(l.recordings.rows[category], verified.name)
		l.recordings.mu.Unlock()
	}
	return nil
}
