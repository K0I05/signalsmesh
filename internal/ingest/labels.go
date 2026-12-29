package ingest

// CheckLabels says what is wrong with the labels of a device, if anything.
func CheckLabels(l map[string]string) string {
	if len(l) > 50 {
		return "at most 50 labels"
	}
	for k, v := range l {
		if !ValidStream(k) { // the same characters as in names of streams
			return "label keys use letters, digits, _ . - (max 64)"
		}
		if len(v) > 200 {
			return "label values are at most 200 characters"
		}
	}
	return ""
}
