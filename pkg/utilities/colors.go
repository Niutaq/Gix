package utilities

// Standard libraries
import "image/color"

// ColorPalette AppColors Colors
// It defines the color palette used throughout the application.
type ColorPalette struct {
	Background  color.NRGBA
	Text        color.NRGBA
	Error       color.NRGBA
	Success     color.NRGBA
	Title       color.NRGBA
	Button      color.NRGBA
	Info        color.NRGBA
	Warning     color.NRGBA
	Primary     color.NRGBA
	Secondary   color.NRGBA
	Light       color.NRGBA
	Dark        color.NRGBA
	Accent1     color.NRGBA
	Accent2     color.NRGBA
	Accent3     color.NRGBA
	Accent4     color.NRGBA
	Accent1Dark color.NRGBA
	Spread      color.NRGBA
}

var DarkPalette = ColorPalette{
	Background:  color.NRGBA{R: 18, G: 19, B: 24, A: 255},
	Text:        color.NRGBA{R: 245, G: 247, B: 252, A: 255},
	Error:       color.NRGBA{R: 235, G: 68, B: 68, A: 255},
	Success:     color.NRGBA{R: 52, G: 199, B: 89, A: 255},
	Title:       color.NRGBA{R: 255, G: 190, B: 20, A: 255},
	Button:      color.NRGBA{R: 42, G: 44, B: 54, A: 255},
	Info:        color.NRGBA{R: 40, G: 195, B: 255, A: 255},
	Warning:     color.NRGBA{R: 255, G: 190, B: 20, A: 255},
	Primary:     color.NRGBA{R: 35, G: 135, B: 255, A: 255},
	Secondary:   color.NRGBA{R: 155, G: 160, B: 175, A: 255},
	Light:       color.NRGBA{R: 26, G: 28, B: 36, A: 255},
	Dark:        color.NRGBA{R: 12, G: 13, B: 17, A: 255},
	Accent1:     color.NRGBA{R: 255, G: 190, B: 20, A: 255},
	Accent2:     color.NRGBA{R: 255, G: 190, B: 20, A: 255},
	Accent3:     color.NRGBA{R: 255, G: 190, B: 20, A: 255},
	Accent4:     color.NRGBA{R: 28, G: 24, B: 12, A: 255},
	Accent1Dark: color.NRGBA{R: 200, G: 145, B: 10, A: 255},
	Spread:      color.NRGBA{R: 255, G: 204, B: 51, A: 235},
}

var LightPalette = ColorPalette{
	Background:  color.NRGBA{R: 255, G: 255, B: 255, A: 255},
	Text:        color.NRGBA{R: 17, G: 24, B: 39, A: 255},
	Error:       color.NRGBA{R: 215, G: 45, B: 45, A: 255},
	Success:     color.NRGBA{R: 22, G: 140, B: 62, A: 255},
	Title:       color.NRGBA{R: 175, G: 110, B: 0, A: 255},
	Button:      color.NRGBA{R: 234, G: 238, B: 246, A: 255},
	Info:        color.NRGBA{R: 185, G: 125, B: 0, A: 255},
	Warning:     color.NRGBA{R: 185, G: 125, B: 0, A: 255},
	Primary:     color.NRGBA{R: 45, G: 52, B: 68, A: 255},
	Secondary:   color.NRGBA{R: 92, G: 100, B: 115, A: 255},
	Light:       color.NRGBA{R: 255, G: 255, B: 255, A: 255},
	Dark:        color.NRGBA{R: 244, G: 246, B: 250, A: 255},
	Accent1:     color.NRGBA{R: 245, G: 176, B: 0, A: 255},
	Accent2:     color.NRGBA{R: 45, G: 52, B: 68, A: 255},
	Accent3:     color.NRGBA{R: 245, G: 176, B: 0, A: 255},
	Accent4:     color.NRGBA{R: 244, G: 246, B: 250, A: 255},
	Accent1Dark: color.NRGBA{R: 175, G: 115, B: 0, A: 255},
	Spread:      color.NRGBA{R: 175, G: 110, B: 0, A: 255},
}

// AppColors is now a pointer that we switch
var AppColors = DarkPalette
