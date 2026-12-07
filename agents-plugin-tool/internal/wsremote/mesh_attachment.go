package wsremote

func (e *MeshEngine) attachmentHostFeatures() []string {
	features := []string{}
	if e.enabled {
		features = append(features, "daemon_room_fanout")
		if e.bridge.attachmentCapable() {
			features = append(features, "attachments")
		}
	}
	return features
}

// Runs on the mesh actor, awakened only by a health capability transition.
func (e *MeshEngine) refreshAttachmentCapabilities() {
	if !e.bridge.attachment.meshDirty.Swap(false) || !e.bound {
		return
	}
	if err := e.sendSnapshots(); err != nil {
		e.failed()
	}
}
