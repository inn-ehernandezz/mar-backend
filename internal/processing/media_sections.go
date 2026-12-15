package processing

import "strings"

const (
	VideoFrameSection       = "Video frame"
	VideoSpeechSection      = "Video transcript"
	ImageDescriptionSection = "Image description"
	ImageTextSection        = "Visible image text"
)

// NormalizeMediaSection translates legacy labels without changing document headings.
func NormalizeMediaSection(contentType, section string) string {
	if strings.HasPrefix(contentType, "video/") {
		switch section {
		case "Lo que se ve":
			return VideoFrameSection
		case "Lo que se oye":
			return VideoSpeechSection
		}
	}
	if SupportedImage(contentType) {
		if suffix, ok := strings.CutPrefix(section, "Texto visible en la imagen"); ok {
			return ImageTextSection + suffix
		}
		if suffix, ok := strings.CutPrefix(section, "Descripción de la imagen"); ok {
			return ImageDescriptionSection + suffix
		}
	}
	return section
}
