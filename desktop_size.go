package main

// Work area is in DIPs, as are Wails window sizes. Leave room for the native
// title bar, frame and breathing space; taskbar space is already excluded.
func desktopSize(workWidth, workHeight int) (int, int) {
	width, height := 1180, 760
	if workWidth > 0 {
		width = min(width, max(1, workWidth-48))
	}
	if workHeight > 0 {
		height = min(height, max(1, workHeight-72))
	}
	return width, height
}
