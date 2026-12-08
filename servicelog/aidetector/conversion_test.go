package aidetector

import (
	"testing"
	"time"

	"github.com/czcorpus/klogproc-core/storage"
	aidetectorCore "github.com/czcorpus/klogproc-core/storage/aidetector"
	"github.com/stretchr/testify/assert"
)

const testLine = `{"timestamp":"2026-12-08T10:27:28","level":"INFO","remote_addr":"2001:718:1e03:ffc2:84d7:a810:2f5e:4ff","method":"POST","path":"/classify","status":200,"duration_s":10.126,"user_agent":"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36"}`

func TestParseAndTransform(t *testing.T) {
	rec, err := NewLineParser(nil).ParseLine(testLine, 1)
	assert.NoError(t, err)
	assert.True(t, rec.IsProcessable())
	assert.True(t, rec.IsQuery())
	assert.Nil(t, rec.ExportError())
	assert.Equal(t, time.Date(2026, 12, 8, 10, 27, 28, 0, time.UTC), rec.GetTime())
	assert.Equal(t, "2001:718:1e03:ffc2:84d7:a810:2f5e:4ff", rec.GetClientIP().String())

	tr := &Transformer{}
	out, err := tr.Transform(rec)
	assert.NoError(t, err)
	tOut := out.(*aidetectorCore.OutputRecord)
	assert.Equal(t, storage.AppTypeAIDetector, tOut.Type)
	assert.Equal(t, "INFO", tOut.Level)
	assert.Equal(t, 10.126, tOut.ProcTime)
	assert.Equal(t, 200, tOut.Status)
	assert.True(t, tOut.IsQuery)
	assert.NotEmpty(t, tOut.ID)
}

func TestIsQuery(t *testing.T) {
	assert.False(t, (&InputRecord{Method: "GET", Path: "/classify"}).IsQuery())
	assert.False(t, (&InputRecord{Method: "POST", Path: "/health"}).IsQuery())
	assert.True(t, (&InputRecord{Method: "POST", Path: "/classify/"}).IsQuery())
}

func TestIsProcessable(t *testing.T) {
	assert.False(t, (&InputRecord{Level: "INFO"}).IsProcessable())
}

func TestExportError(t *testing.T) {
	err := (&InputRecord{Method: "POST", Path: "/classify", Status: 500}).ExportError()
	assert.Equal(t, "HTTP 500", err.String())
}

func TestGetTimeVariants(t *testing.T) {
	exp := time.Date(2026, 12, 8, 10, 27, 28, 0, time.UTC)
	assert.True(t, exp.Equal((&InputRecord{Timestamp: "2026-12-08T10:27:28.123456"}).GetTime()))
	assert.True(t, exp.Equal((&InputRecord{Timestamp: "2026-12-08T10:27:28Z"}).GetTime()))
	assert.True(t, exp.Equal((&InputRecord{Timestamp: "2026-12-08T11:27:28+01:00"}).GetTime()))
}
