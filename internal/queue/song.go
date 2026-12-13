package queue

type Song struct {
	id             int
	url            string
	title          string
	duration       string
	thumbnail      string
	requestedByID  string
	requestedByTag string
	position       int
	seekTime       int
	uploader       string
	isLive         bool

	autoMixOverrides Overrides
}

type SongFields struct {
	ID             int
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

	AutoMixOverrides Overrides
}

func CreateSong(fields *SongFields) *Song {
	return &Song{
		id:               fields.ID,
		url:              fields.URL,
		title:            fields.Title,
		duration:         fields.Duration,
		thumbnail:        fields.Thumbnail,
		requestedByID:    fields.RequestedByID,
		requestedByTag:   fields.RequestedByTag,
		position:         fields.Position,
		seekTime:         fields.SeekTime,
		uploader:         fields.Uploader,
		isLive:           fields.IsLive,
		autoMixOverrides: fields.AutoMixOverrides,
	}
}

func (s *Song) ID() int {
	return s.id
}

func (s *Song) URL() string {
	return s.url
}

func (s *Song) Title() string {
	return s.title
}

func (s *Song) Duration() string {
	return s.duration
}

func (s *Song) Thumbnail() string {
	return s.thumbnail
}

func (s *Song) RequestedByID() string {
	return s.requestedByID
}

func (s *Song) RequestedByTag() string {
	return s.requestedByTag
}

func (s *Song) Position() int {
	return s.position
}

func (s *Song) SeekTime() int {
	return s.seekTime
}

func (s *Song) Uploader() string {
	return s.uploader
}

func (s *Song) IsLive() bool {
	return s.isLive
}

func (s *Song) AutoMixOverrides() Overrides {
	return s.autoMixOverrides
}
