package queue

type Song struct {
	ID             int
	GuildID        string
	URL            string
	Title          string
	Duration       string
	Thumbnail      string
	RequestedByID  string
	RequestedByTag string
	Position       int
	SeekTime       int
	Uploader       string
	IsLive         bool

	AutoMixOverrides map[string]string
}
