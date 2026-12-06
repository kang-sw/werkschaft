package wsdashboard

// AllImages returns every attached image for the held message, combining
// selection-owned images and loose images without duplicates.

func (h HeldView) AllImages() []AttachmentView {
	return collectBubbleImages(h.Content, h.Images)
}
