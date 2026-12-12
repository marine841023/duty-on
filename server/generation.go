package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const generationQuota = 1 << 30

var generationID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

type generationReference struct {
	Asset       string `json:"asset"`
	Description string `json:"description"`
}

type generationAction struct {
	VideoMode   string                `json:"videoMode"`
	References  []generationReference `json:"references"`
	Description string                `json:"description"`
	Prompt      string                `json:"prompt"`
	FirstPrompt string                `json:"firstPrompt,omitempty"`
	LastPrompt  string                `json:"lastPrompt,omitempty"`
	First       string                `json:"first"`
	Last        string                `json:"last"`
	Linked      bool                  `json:"linked"`
	Text        string                `json:"text"`
	SpokenText  string                `json:"spokenText"`
	Speed       float64               `json:"speed"`
}

type generationDraft struct {
	Name           string                      `json:"name"`
	Work           string                      `json:"work"`
	Profile        string                      `json:"profile"`
	Sources        string                      `json:"sources"`
	Reference      string                      `json:"reference"`
	PrepareStyle   string                      `json:"prepareStyle,omitempty"`
	Subject        string                      `json:"subject"`
	CharacterBrief string                      `json:"characterBrief"`
	Constraints    string                      `json:"constraints"`
	Base           string                      `json:"base"`
	ImagePrompt    string                      `json:"imagePrompt"`
	VoiceSample    string                      `json:"voiceSample"`
	VoiceID        string                      `json:"voiceId"`
	Consent        bool                        `json:"consent"`
	Background     string                      `json:"background"`
	Resolution     string                      `json:"resolution"`
	FPS            int                         `json:"fps"`
	Size           int                         `json:"size"`
	Similarity     float64                     `json:"similarity"`
	Budget         int                         `json:"budgetCents"`
	Actions        map[string]generationAction `json:"actions"`
}

type generationAsset struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	MIME    string    `json:"mime"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
}

type editRegion struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Right  int `json:"right"`
	Bottom int `json:"bottom"`
}

type generationRequest struct {
	Region      *editRegion `json:"region,omitempty"`
	Kind        string      `json:"kind"`
	State       string      `json:"state"`
	Target      string      `json:"target"`
	Source      string      `json:"source"`
	Instruction string      `json:"instruction"`
	Count       int         `json:"count"`
	Idempotency string      `json:"idempotency"`
	Quote       string      `json:"quote"`
}

type generationResearchTrace struct {
	Queries   []string `json:"queries"`
	Outcomes  []string `json:"outcomes"`
	System    string   `json:"system,omitempty"`
	UserInput string   `json:"userInput,omitempty"`
	Reply     *string  `json:"reply,omitempty"`
}

func (t *generationResearchTrace) valid() bool {
	if len(t.Queries) > 4 || len(t.Outcomes) > len(t.Queries) || len(t.System) > 4096 || len(t.UserInput) > 80000 || (t.Reply != nil && len(*t.Reply) > 40000) {
		return false
	}
	for _, q := range t.Queries {
		if len(q) > 1500 {
			return false
		}
	}
	for _, outcome := range t.Outcomes {
		if len(outcome) > 128 {
			return false
		}
	}
	return true
}

type characterEvidence struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	Excerpt string `json:"excerpt"`
}

var firstWorkTitle = regexp.MustCompile(`《([^《》]+)》`)
var workSeparators = regexp.MustCompile(`[[:space:]：《》:·]+`)

func promptTaskSettings(settings map[string]string, job *generationJob) map[string]string {
	result := generationTaskSettings(settings, job.Request.Kind, job.Models["image"])
	if job.Request.Kind == "rewrite" && job.Request.Target == "prompt" && settings["ARK_VISION"] != "true" {
		for _, key := range []string{"DASHSCOPE_API_KEY", "DASHSCOPE_BASE_URL", "DASHSCOPE_WORKSPACE_ID", "DASHSCOPE_REGION"} {
			result[key] = settings[key]
		}
	}
	return result
}

// Recover the cited snippets for the exact dossier the user adopted, within this project.
func adoptedPromptEvidence(project *generationProject, job *generationJob) []characterEvidence {
	if job.Request.Kind != "rewrite" || job.Request.Target != "prompt" {
		return nil
	}
	d := job.Snapshot
	if d.Profile == "" || d.Sources == "" {
		return nil
	}
	for _, prev := range project.Jobs {
		if prev.Request.Kind != "research" || prev.Status != "succeeded" || prev.ResearchTrace == nil || strings.TrimSpace(prev.Snapshot.Name) != strings.TrimSpace(d.Name) {
			continue
		}
		var result struct{ Profile, Sources string }
		if json.Unmarshal([]byte(prev.Text), &result) != nil || result.Profile != d.Profile || result.Sources != d.Sources {
			continue
		}
		work := workSeparators.ReplaceAllString(d.Work, "")
		if work != workSeparators.ReplaceAllString(prev.Snapshot.Work, "") {
			// A corrected title must be the one explicitly identifying this character in the opening statement.
			opening, _, _ := strings.Cut(d.Profile, "。")
			title := firstWorkTitle.FindStringSubmatch(opening)
			if len(title) < 2 || !strings.Contains(opening, d.Name) || work == "" || workSeparators.ReplaceAllString(title[1], "") != work {
				continue
			}
		}
		var input struct{ SearchEvidence []characterEvidence }
		if json.Unmarshal([]byte(prev.ResearchTrace.UserInput), &input) != nil {
			continue
		}
		var cited []characterEvidence
		for n, url := range strings.Split(result.Sources, "\n") {
			for _, row := range input.SearchEvidence {
				if row.URL == url && url != "" && row.Excerpt != "" {
					row.ID = "P" + strconv.Itoa(n+1)
					cited = append(cited, row)
					break
				}
			}
		}
		if len(cited) > 0 {
			return cited
		}
	}
	return nil
}

type generationJob struct {
	PreviewOf     string                   `json:"previewOf,omitempty"`
	ImagePrompt   string                   `json:"imagePrompt,omitempty"`
	ResearchTrace *generationResearchTrace `json:"researchTrace,omitempty"`
	ID            string                   `json:"id"`
	Request       generationRequest        `json:"request"`
	Snapshot      generationDraft          `json:"snapshot"`
	Models        map[string]string        `json:"models"`
	Status        string                   `json:"status"`
	Phase         string                   `json:"phase"`
	RemoteID      string                   `json:"remoteId"`
	Output        string                   `json:"output"`
	Original      string                   `json:"original"`
	Master        string                   `json:"master"`
	Text          string                   `json:"text"`
	VoiceID       string                   `json:"voiceId"`
	Error         string                   `json:"error"`
	Estimate      int                      `json:"estimateCents"`
	CreditCost    int                      `json:"creditCost"`
	Billing       string                   `json:"billing"`
	Cancel        bool                     `json:"cancel"`
	Lease         string                   `json:"-"`
	Until         time.Time                `json:"leaseUntil"`
	Created       time.Time                `json:"created"`
	Updated       time.Time                `json:"updated"`
}

type generationProject struct {
	Character    string                     `json:"character"`
	Rev          int                        `json:"rev"`
	Draft        generationDraft            `json:"draft"`
	Assets       map[string]generationAsset `json:"assets"`
	Jobs         []*generationJob           `json:"jobs"`
	Selected     map[string]string          `json:"selected"`
	Published    []map[string]string        `json:"published"`
	ArchivedCost int                        `json:"archivedCostCents"`
	Submissions  map[string]bool            `json:"-"`
}

const bailianImageModel = "qwen-image-3.0-pro"

func imageProvider() string {
	return generationEnv("IMAGE_PROVIDER", "aliyun")
}

func imageBackend(settings map[string]string) (model string, configured bool) {
	switch imageProvider() {
	case "aliyun":
		return bailianImageModel, settings["DASHSCOPE_API_KEY"] != ""
	case "packy":
		return settings["PACKY_IMAGE_MODEL"], settings["PACKY_API_KEY"] != ""
	default:
		return "", false
	}
}

func generationModels(settings map[string]string) map[string]string {
	model, _ := imageBackend(settings)
	return map[string]string{"text": settings["ARK_MODEL"], "image": model, "video": settings["MINIMAX_VIDEO_MODEL"], "speech": settings["COSYVOICE_MODEL"]}
}

func generationEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func (app *App) generationAllowed(uid string) bool {
	_, ok := app.store.FindUserByID(uid)
	return ok
}

var voiceActionNames = map[string]string{"welcome": "桌宠上线", "sleeping": "空闲中", "working": "忙碌中", "alert": "需要确认"}

func selectedSpeechName(state, original string) string {
	return voiceActionNames[state] + filepath.Ext(original)
}

var voiceScenes = []string{"welcome", "sleeping", "working", "alert"}
var sampleLines = map[string]string{
	"welcome": "你好，我上线啦！今天也一起加油吧。", "sleeping": "忙完啦，我在这里陪你休息一会儿。",
	"working": "开工啦，我陪你一起专心做事。", "alert": "有件事需要你确认一下哦。",
}

func previewLine(draft generationDraft, state string) generationAction {
	a := draft.Actions[state]
	a.Text = strings.TrimSpace(a.Text)
	a.SpokenText = strings.TrimSpace(a.SpokenText)
	if a.Text == "" {
		a.Text = sampleLines[state]
	}
	if a.Speed == 0 {
		a.Speed = 1
	}
	return a
}

func newGenerationProject(character string) *generationProject {
	actions := map[string]generationAction{}
	for _, state := range []string{"sleeping", "working", "alert"} {
		actions[state] = generationAction{VideoMode: "frames", References: []generationReference{}, Linked: true, Speed: 1}
	}
	return &generationProject{Character: character, Draft: generationDraft{Budget: 4500, Background: "green", Resolution: "768P", FPS: 15, Size: 480, Similarity: 0.18, Actions: actions}, Assets: map[string]generationAsset{}, Selected: map[string]string{}, Jobs: []*generationJob{}, Published: []map[string]string{}, Submissions: map[string]bool{}}
}

func generationReserved(project *generationProject) int {
	reserved := project.ArchivedCost
	for _, job := range project.Jobs {
		if job.Billing != "released" {
			reserved += job.Estimate
		}
	}
	return reserved
}

func validateGenerationDraft(project *generationProject, draft generationDraft, models map[string]string) error {
	if len(draft.Name) > 240 || len(draft.Work) > 600 || len(draft.Profile) > 18000 || len(draft.Sources) > 12000 || len(draft.ImagePrompt) > 18000 || len(draft.Subject) > 1200 || len(draft.CharacterBrief) > 18000 || len(draft.Constraints) > 6000 {
		return errors.New("草稿字段过长")
	}
	if _, ok := prepareStyleDirections[draft.PrepareStyle]; !ok {
		return errors.New("请选择有效的基准图风格")
	}
	if draft.Background != "green" && draft.Background != "blue" {
		return errors.New("请选择绿色或蓝色背景")
	}
	if draft.Resolution != "480P" && draft.Resolution != "768P" && draft.Resolution != "2K" {
		return errors.New("视频规格无效")
	}
	if draft.FPS < 10 || draft.FPS > 24 || draft.Size < 240 || draft.Size > 640 || draft.Similarity < 0.01 || draft.Similarity > 0.5 {
		return errors.New("后处理参数无效")
	}
	welcome, hasWelcome := draft.Actions["welcome"]
	if hasWelcome && (len(welcome.Text) > 1200 || len(welcome.SpokenText) > 1200 || welcome.Speed < 0.5 || welcome.Speed > 2) {
		return errors.New("上线配音参数无效")
	}
	if len(draft.Actions) != 3 && !(hasWelcome && len(draft.Actions) == 4) {
		return errors.New("必须包含三种动作")
	}
	for _, state := range []string{"sleeping", "working", "alert"} {
		action, ok := draft.Actions[state]
		if !ok || len(action.Prompt) > 20000 || len(action.FirstPrompt) > 6000 || len(action.LastPrompt) > 6000 || len(action.Description) > 6000 || len(action.Text) > 1200 || len(action.SpokenText) > 1200 || action.Speed < 0.5 || action.Speed > 2 {
			return errors.New("动作或语音参数无效")
		}
		if (action.VideoMode != "" && action.VideoMode != "frames" && action.VideoMode != "references") || len(action.References) > 9 {
			return errors.New("视频模式无效，参考图片最多 9 张")
		}
		seen := map[string]bool{}
		for _, reference := range action.References {
			if reference.Asset == "" || !strings.HasPrefix(project.Assets[reference.Asset].MIME, "image/") || seen[reference.Asset] || len(reference.Description) > 1200 {
				return errors.New("参考图不属于当前项目、重复或说明过长")
			}
			seen[reference.Asset] = true
		}
		for _, id := range []string{action.First, action.Last} {
			if id != "" && !strings.HasPrefix(project.Assets[id].MIME, "image/") {
				return errors.New("首尾帧不属于当前项目或格式无效")
			}
		}
	}
	if draft.Base != "" && !strings.HasPrefix(project.Assets[draft.Base].MIME, "image/") {
		return errors.New("基准图无效")
	}
	if draft.Reference != "" && !strings.HasPrefix(project.Assets[draft.Reference].MIME, "image/") {
		return errors.New("原始参考图不属于当前项目或格式无效")
	}
	if draft.VoiceSample != "" && !strings.HasPrefix(project.Assets[draft.VoiceSample].MIME, "audio/") {
		return errors.New("声音素材无效")
	}
	if draft.VoiceID != "" {
		found := false
		for _, job := range project.Jobs {
			if job.Status == "succeeded" && job.VoiceID == draft.VoiceID && job.Models["speech"] == models["speech"] {
				found = true
			}
		}
		if !found {
			return errors.New("音色尚未创建，或与当前合成模型不兼容")
		}
	}
	return nil
}

func generationFrames(draft generationDraft, state string) (string, string) {
	action := draft.Actions[state]
	first := action.First
	last := action.Last
	if action.Linked {
		last = first
	}
	return first, last
}

// An empty style keeps the original appearance for existing drafts.
var prepareStyleDirections = map[string]string{
	"":          "原画风。沿用参考图的线条、上色、材质和身体比例。",
	"realistic": "写实版。用符合该物种或角色设定的自然比例重绘，表现皮肤、毛发、织物或金属的真实纹理，以柔和光线塑造体积，保留原本的年龄感和神态。",
	"chibi":     "Q 版。放大头部、缩短躯干和四肢，以圆润的轮廓和简洁色块重新设计。把最有辨识度的五官、花纹或关键配饰画清楚，让角色缩小后仍容易认出。",
	"anime":     "动漫插画版。以清晰线稿和分层赛璐璐色块重新绘制，提炼五官和服装褶皱，让发型、服装剪影和标志性配饰清楚可辨。",
}

// imageJobPrompt is shared by the price confirmation and the worker job snapshot.
func imageJobPrompt(d generationDraft, r generationRequest) string {
	if r.Kind != "prepare" && r.Kind != "image" {
		return ""
	}
	if r.Region != nil {
		return "输入图为基准图选区的局部特写。按要求编辑这个局部，保持原有构图、位置、比例、画风和边缘衔接，保留画布上的补边。\n修改要求：" + strings.TrimSpace(r.Instruction)
	}
	var lines []string
	if r.Kind == "prepare" {
		subject := strings.TrimSpace(d.Subject)
		if subject == "" {
			subject = "原图最主要角色"
		}
		lines = append(lines, "从参考原图提取单一角色，目标："+subject+"。移除原背景、文字、场景和其他人物。保留能辨认角色的五官特征、发型、服装、配色、物种和标志性配饰。使用符合该角色身体结构的自然静止姿势，全身居中，四周留安全边距。缺失部位仅按可见部分合理补全。")
	}
	for _, item := range [][2]string{{"角色", d.Name}, {"作品 / 版本", d.Work}, {"用户描述", d.CharacterBrief}, {"已确认的档案", d.Profile}, {"形象设计提示词", d.ImagePrompt}, {"用户限制", d.Constraints}, {"本次要求", r.Instruction}} {
		if strings.TrimSpace(item[1]) != "" {
			lines = append(lines, item[0]+"："+item[1])
		}
	}
	if r.Kind == "prepare" {
		lines = append(lines, "基准图风格："+prepareStyleDirections[d.PrepareStyle], "以所选风格决定头身比例、线条与材质表现，以参考原图确定角色身份。")
	}
	if state, side, ok := strings.Cut(r.Target, ":"); ok {
		action := d.Actions[state]
		title, prompt := "首帧", action.FirstPrompt
		if side == "last" {
			title, prompt = "尾帧", action.LastPrompt
		}
		lines = append(lines, "输入参考图是当前选用的角色基准图。以图中角色的外观、比例、画风和构图为准，依据对应帧的描述调整姿势和神态。", "动作设计："+action.Description, "动画提示词："+action.Prompt, "只画一个静止姿势。"+title+"提示词："+prompt)
	}
	bg := "绿色 #00FF00"
	if d.Background == "blue" {
		bg = "蓝色 #0000FF"
	}
	lines = append(lines, "保持角色身份、服装、物种和身体结构。不要添加未经指定的肢体或场景道具。完整角色居中，统一纯"+bg+"背景，无渐变、阴影或文字。")
	return strings.Join(lines, "\n")
}

// The worker sends one 2K output request per candidate, with at most one reference.
func imageEstimate(draft generationDraft, input generationRequest, model string) (int, error) {
	switch model {
	case "gpt-image-2.6-flare", "gpt-image-2.6-sunburst":
		return 10, nil
	case bailianImageModel:
		reference := draft.Base
		if input.Kind == "prepare" {
			reference = draft.Reference
		}
		if reference != "" {
			return 52, nil
		}
		return 50, nil
	default:
		return 0, errors.New("图片模型没有可用报价")
	}
}

func generationEstimate(project *generationProject, input generationRequest, modelOptions ...map[string]string) (int, error) {
	if input.Count < 1 || input.Count > 3 || len(input.Instruction) > 6000 {
		return 0, errors.New("候选数量应为 1–3，修改要求不超过 2000 字")
	}
	if r := input.Region; r != nil {
		if input.Kind != "image" || input.Target != "base" || input.Source == "" || input.Source != project.Draft.Base || !strings.HasPrefix(project.Assets[input.Source].MIME, "image/") {
			return 0, errors.New("请重新选择当前项目的基准图并框选修改位置")
		}
		if r.Left < 0 || r.Top < 0 || r.Right > 10000 || r.Bottom > 10000 || r.Left >= r.Right || r.Top >= r.Bottom || strings.TrimSpace(input.Instruction) == "" {
			return 0, errors.New("请框选有效区域并填写局部修改要求")
		}
	}
	action, validState := project.Draft.Actions[input.State]
	validState = validState && input.State != "welcome"
	cost := 0
	switch input.Kind {
	case "research", "design", "rewrite":
		if strings.TrimSpace(project.Draft.Name) == "" {
			return 0, errors.New("请先填写用于联网查证的角色名称")
		}
		if input.Kind == "rewrite" && !validState {
			return 0, errors.New("动作无效")
		}
		if input.Kind == "rewrite" && input.Target == "prompt" && !strings.HasPrefix(project.Assets[project.Draft.Base].MIME, "image/") {
			return 0, errors.New("请先在第二步选用角色基准图，再生成动画提示词")
		}
		cost = 20
	case "prepare":
		if input.Target != "base" || project.Draft.Reference == "" || !strings.HasPrefix(project.Assets[project.Draft.Reference].MIME, "image/") {
			return 0, errors.New("请先上传当前项目的角色原图，整理目标必须为基准图")
		}
	case "image":
		if input.Target != "base" && input.Target != "sleeping:first" && input.Target != "sleeping:last" && input.Target != "working:first" && input.Target != "working:last" && input.Target != "alert:first" && input.Target != "alert:last" {
			return 0, errors.New("图片目标无效")
		}
		if state, side, ok := strings.Cut(input.Target, ":"); ok {
			if !strings.HasPrefix(project.Assets[project.Draft.Base].MIME, "image/") {
				return 0, errors.New("请先在第二步选用角色基准图，再抽首尾帧")
			}
			frame := project.Draft.Actions[state]
			if (side == "first" && strings.TrimSpace(frame.FirstPrompt) == "") || (side == "last" && strings.TrimSpace(frame.LastPrompt) == "") {
				return 0, errors.New("请填写对应的首帧或尾帧提示词")
			}
		}
		if input.Target == "base" && input.Region == nil && strings.TrimSpace(project.Draft.ImagePrompt) == "" && strings.TrimSpace(project.Draft.Profile) == "" {
			return 0, errors.New("请填写图片提示词")
		}
	case "video":
		first, last := generationFrames(project.Draft, input.State)
		if !validState || first == "" || last == "" || strings.TrimSpace(action.Prompt) == "" {
			return 0, errors.New("请先填写动画提示词并选用首帧和尾帧，再抽动画候选")
		}
		model := "MiniMax-H3-Lite"
		if len(modelOptions) > 0 {
			model = modelOptions[0]["video"]
		}
		rates := map[string]map[string]int{
			"MiniMax-H3":           {"768P": 50, "2K": 80},
			"MiniMax-H3-Lite":      {"480P": 16, "768P": 26},
			"MiniMax-H3-Highspeed": {"480P": 26, "768P": 40},
			"MiniMax-H3-Max":       {"480P": 33, "768P": 50},
		}
		rate := rates[model][project.Draft.Resolution]
		if rate == 0 {
			return 0, errors.New("视频模型不支持当前分辨率")
		}
		cost = rate * 5
	case "clone":
		if !project.Draft.Consent || project.Draft.VoiceSample == "" {
			return 0, errors.New("请上传声音并确认素材授权")
		}
		cost = 20 + 2*len(voiceScenes)
	case "previews":
		parent := previewVoice(project, input.Source)
		if input.Count != 1 || parent == nil || (len(modelOptions) > 0 && modelOptions[0]["speech"] != parent.Models["speech"]) {
			return 0, errors.New("请选择可用的音色版本")
		}
		cost = 2 * len(voiceScenes)
	case "speech":
		if sampleLines[input.State] == "" || project.Draft.VoiceID == "" {
			return 0, errors.New("请先选用音色并选择配音场景")
		}
		cost = 2
	case "process":
		if !validState || !strings.HasPrefix(project.Assets[input.Source].MIME, "video/") {
			return 0, errors.New("请选择本项目的原视频")
		}
	default:
		return 0, errors.New("生成类型无效")
	}
	if input.Kind == "image" || input.Kind == "prepare" {
		model := bailianImageModel
		if len(modelOptions) > 0 {
			model = modelOptions[0]["image"]
		}
		var err error
		cost, err = imageEstimate(project.Draft, input, model)
		if err != nil {
			return 0, err
		}
	}
	return cost * input.Count, nil
}
