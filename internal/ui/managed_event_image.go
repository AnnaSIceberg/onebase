package ui

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
)

func (s *Server) managedEventImage(r *http.Request, files *processorTempFiles) (string, error) {
	const inputName = "_ob_form_image"
	if r.MultipartForm == nil || len(r.MultipartForm.File[inputName]) != 1 {
		return "", fmt.Errorf("Выберите одно изображение JPEG или PNG")
	}
	file, header, err := r.FormFile(inputName)
	if err != nil {
		return "", fmt.Errorf("загрузка изображения: %w", err)
	}
	defer closeRead("загруженное изображение формы", file)
	data, err := readUploadedBytes(file, min(s.effectiveUploadLimit(), int64(8<<20)))
	if err != nil {
		return "", err
	}
	mime, ok := allowedImageMime(data)
	name := processorUploadBaseName(header.Filename)
	ext := strings.ToLower(filepath.Ext(name))
	jpeg := mime == "image/jpeg" && (ext == ".jpg" || ext == ".jpeg")
	png := mime == "image/png" && ext == ".png"
	if !ok || (!jpeg && !png) {
		return "", fmt.Errorf("Выберите изображение JPEG или PNG с соответствующим расширением файла")
	}
	return files.save(inputName, name, data)
}
