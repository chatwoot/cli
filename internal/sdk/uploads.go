package sdk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"time"
)

// uploadTimeout replaces the client's usual timeout, which is too short for a
// video on a slow connection.
const uploadTimeout = 10 * time.Minute

type UploadsService struct {
	client *Client
}

// Upload is a stored file. Anyone with FileURL can open it.
type Upload struct {
	FileURL string `json:"file_url"`
	BlobID  BlobID `json:"blob_id"`
}

// BlobID is a string from Chatwoot v4.9.0 on, and a number before that.
type BlobID string

func (id *BlobID) UnmarshalJSON(data []byte) error {
	var text string
	if json.Unmarshal(data, &text) == nil {
		*id = BlobID(text)
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		return err
	}
	*id = BlobID(number)
	return nil
}

// Create uploads one file. The server checks neither its type nor its size.
func (s *UploadsService) Create(filename, contentType string, content io.Reader) (*Upload, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {multipart.FileContentDisposition("attachment", filename)},
		"Content-Type":        {contentType},
	})
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, content); err != nil {
		return nil, fmt.Errorf("read %s: %w", filename, err)
	}
	if err := form.Close(); err != nil {
		return nil, err
	}

	client := s.client.withTimeout(uploadTimeout)
	req, err := client.request(http.MethodPost, "/upload", &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())

	var upload Upload
	if err := client.do(req, &upload); err != nil {
		return nil, err
	}
	return &upload, nil
}
