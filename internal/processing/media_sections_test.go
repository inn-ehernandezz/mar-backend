package processing

import "testing"

func TestNormalizeMediaSection(t *testing.T) {
	for _, tc := range []struct {
		contentType, section, want string
	}{
		{"video/mp4", "Lo que se ve", VideoFrameSection},
		{"video/webm", "Lo que se oye", VideoSpeechSection},
		{"video/mp4", VideoFrameSection, VideoFrameSection},
		{"image/png", "Texto visible en la imagen · Tesseract", ImageTextSection + " · Tesseract"},
		{"image/jpeg", "Descripción de la imagen", ImageDescriptionSection},
		{"application/pdf", "Lo que se ve", "Lo que se ve"},
	} {
		if got := NormalizeMediaSection(tc.contentType, tc.section); got != tc.want {
			t.Errorf("NormalizeMediaSection(%q, %q) = %q; want %q", tc.contentType, tc.section, got, tc.want)
		}
	}
}
