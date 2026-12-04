package plost

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
)

type backupMultipart struct {
	values map[string]string
	file   *os.File
}

func (f *backupMultipart) close() {
	if f.file != nil {
		f.file.Close()
		_ = os.Remove(f.file.Name())
		f.file = nil
	}
}

func backupTransferError(err error) error {
	var safe safeError
	if errors.As(err, &safe) {
		return failure(400, safe.Error())
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return failure(400, "无法写入备份临时文件，请检查磁盘空间和权限")
	}
	return failure(400, err.Error())
}

// MultipartReader keeps field counts and field sizes bounded without buffering
// the backup in RAM or spilling it into an unrelated system temporary directory.
func (a *App) readBackupMultipart(r *http.Request, reserve int64) (_ *backupMultipart, err error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, failure(400, "上传格式无效")
	}
	form := &backupMultipart{values: make(map[string]string)}
	defer func() {
		if err != nil {
			form.close()
		}
	}()
	for count := 0; ; count++ {
		part, e := reader.NextPart()
		if e == io.EOF {
			return form, nil
		}
		if e != nil {
			return nil, failure(400, "上传格式无效或文件不完整")
		}
		if count >= 8 {
			return nil, failure(400, "上传字段过多")
		}
		name := part.FormName()
		if part.FileName() != "" {
			if name != "file" || form.file != nil {
				return nil, failure(400, "请选择一个备份文件")
			}
			if e = requireBackupSpace(a.cfg.DataDir, reserve); e != nil {
				return nil, e
			}
			form.file, e = os.CreateTemp(a.cfg.DataDir, ".backup-upload-*.plostbk")
			if e != nil {
				return nil, e
			}
			writer := &backupSpaceWriter{file: form.file, dir: a.cfg.DataDir, reserve: reserve}
			if _, e = io.CopyBuffer(writer, backupContextReader{r.Context(), part}, make([]byte, chunkSize)); e != nil {
				return nil, backupTransferError(e)
			}
		} else {
			switch name {
			case "password", "currentPassword", "confirmation", "source", "validationToken":
			default:
				return nil, failure(400, "上传字段无效")
			}
			if _, exists := form.values[name]; exists {
				return nil, failure(400, "上传字段重复")
			}
			value, e := io.ReadAll(io.LimitReader(part, 4097))
			if e != nil {
				return nil, failure(400, "上传格式无效")
			}
			if len(value) > 4096 {
				return nil, failure(400, "上传字段过大")
			}
			form.values[name] = string(value)
		}
		if e = part.Close(); e != nil {
			return nil, failure(400, "上传文件不完整")
		}
	}
}
