package jsplugin

import "github.com/QuantumNous/new-api/pluginkit"

// The plugin API v1 contract, host utilities and execution engine live in
// the pluginkit module. These names keep the package surface new-api code
// has always used.

type (
	Attachment             = pluginkit.Attachment
	AuthMeta               = pluginkit.AuthMeta
	AuthorMeta             = pluginkit.AuthorMeta
	BalanceResult          = pluginkit.BalanceResult
	BalanceStep            = pluginkit.BalanceStep
	BalanceWindow          = pluginkit.BalanceWindow
	BodyKind               = pluginkit.BodyKind
	ConfigSchema           = pluginkit.ConfigSchema
	ConvertInput           = pluginkit.ConvertInput
	ConvertedForm          = pluginkit.ConvertedForm
	ConvertedFormFile      = pluginkit.ConvertedFormFile
	ConvertedRequest       = pluginkit.ConvertedRequest
	ConvertedResponse      = pluginkit.ConvertedResponse
	Credential             = pluginkit.Credential
	CredentialContext      = pluginkit.CredentialContext
	CredentialResult       = pluginkit.CredentialResult
	CredentialSummary      = pluginkit.CredentialSummary
	Engine                 = pluginkit.Engine
	ExchangedToken         = pluginkit.ExchangedToken
	FetchRequest           = pluginkit.FetchRequest
	FetchResponse          = pluginkit.FetchResponse
	Fetcher                = pluginkit.Fetcher
	Fixture                = pluginkit.Fixture
	FixtureCase            = pluginkit.FixtureCase
	FixtureReport          = pluginkit.FixtureReport
	HookContext            = pluginkit.HookContext
	HookError              = pluginkit.HookError
	HostProtocolDefinition = pluginkit.HostProtocolDefinition
	HostProtocolOperation  = pluginkit.HostProtocolOperation
	JSONState              = pluginkit.JSONState
	LoadedPlugin           = pluginkit.LoadedPlugin
	LocalizedText          = pluginkit.LocalizedText
	LoginContext           = pluginkit.LoginContext
	LoginField             = pluginkit.LoginField
	LoginStep              = pluginkit.LoginStep
	MediaInfo              = pluginkit.MediaInfo
	MediaReader            = pluginkit.MediaReader
	MediaSource            = pluginkit.MediaSource
	MediaText              = pluginkit.MediaText
	Meta                   = pluginkit.Meta
	OIDCVerifier           = pluginkit.OIDCVerifier
	OIDCVerifyRequest      = pluginkit.OIDCVerifyRequest
	Options                = pluginkit.Options
	ParamOverrideFunc      = pluginkit.ParamOverrideFunc
	PrepareInput           = pluginkit.PrepareInput
	PreparedRequest        = pluginkit.PreparedRequest
	ProtocolClaim          = pluginkit.ProtocolClaim
	ProtocolMode           = pluginkit.ProtocolMode
	ProtocolRequestContext = pluginkit.ProtocolRequestContext
	RawJSON                = pluginkit.RawJSON
	ReplyMask              = pluginkit.ReplyMask
	ReplyOutput            = pluginkit.ReplyOutput
	ReplyResult            = pluginkit.ReplyResult
	RequestFile            = pluginkit.RequestFile
	RequestForm            = pluginkit.RequestForm
	ResultError            = pluginkit.ResultError
	Route                  = pluginkit.Route
	RouteBinding           = pluginkit.RouteBinding
	RouteRequestContext    = pluginkit.RouteRequestContext
	RouteType              = pluginkit.RouteType
	Sample                 = pluginkit.Sample
	ScheduledContext       = pluginkit.ScheduledContext
	ScheduledResult        = pluginkit.ScheduledResult
	SignResult             = pluginkit.SignResult
	StreamEvent            = pluginkit.StreamEvent
	StreamResult           = pluginkit.StreamResult
	TransformChannel       = pluginkit.TransformChannel
	TransformContext       = pluginkit.TransformContext
	TransformError         = pluginkit.TransformError
	TransformFinding       = pluginkit.TransformFinding
	TransformInstance      = pluginkit.TransformInstance
	TransformMedia         = pluginkit.TransformMedia
	TransformRequest       = pluginkit.TransformRequest
	TransformResult        = pluginkit.TransformResult
	TransformScope         = pluginkit.TransformScope
	TransformSummary       = pluginkit.TransformSummary
	TransformToken         = pluginkit.TransformToken
	TransformUser          = pluginkit.TransformUser
	UnknownMetaFieldError  = pluginkit.UnknownMetaFieldError
	UpstreamError          = pluginkit.UpstreamError
	UpstreamResponse       = pluginkit.UpstreamResponse
	UsageExample           = pluginkit.UsageExample
	UsageFieldSchema       = pluginkit.UsageFieldSchema
	UsageProfile           = pluginkit.UsageProfile
	WebSocketMessage       = pluginkit.WebSocketMessage
	WebSocketRequest       = pluginkit.WebSocketRequest
)

const (
	APIVersion1              = pluginkit.APIVersion1
	BodyForm                 = pluginkit.BodyForm
	BodyJSON                 = pluginkit.BodyJSON
	BodyMultipart            = pluginkit.BodyMultipart
	BodyNone                 = pluginkit.BodyNone
	CapabilityDurationAuto   = pluginkit.CapabilityDurationAuto
	CapabilityJSONClone      = pluginkit.CapabilityJSONClone
	CapabilityJSONOrder      = pluginkit.CapabilityJSONOrder
	CapabilityMediaRead      = pluginkit.CapabilityMediaRead
	CapabilitySubmitSSEDelta = pluginkit.CapabilitySubmitSSEDelta
	CredentialType           = pluginkit.CredentialType
	DefaultCallTimeout       = pluginkit.DefaultCallTimeout
	DefaultConcurrency       = pluginkit.DefaultConcurrency
	LoginStepDevice          = pluginkit.LoginStepDevice
	LoginStepDone            = pluginkit.LoginStepDone
	LoginStepFields          = pluginkit.LoginStepFields
	LoginStepPaste           = pluginkit.LoginStepPaste
	LoginStepPending         = pluginkit.LoginStepPending
	LoginStepRedirect        = pluginkit.LoginStepRedirect
	MaxCheckKeyMessageRunes  = pluginkit.MaxCheckKeyMessageRunes
	MaxCredentialBytes       = pluginkit.MaxCredentialBytes
	MaxFetchBodyBytes        = pluginkit.MaxFetchBodyBytes
	MaxIconDataURIBytes      = pluginkit.MaxIconDataURIBytes
	MaxJSONToolBytes         = pluginkit.MaxJSONToolBytes
	MaxLoginSessionBytes     = pluginkit.MaxLoginSessionBytes
	MaxMediaTextChars        = pluginkit.MaxMediaTextChars
	MaxMetaBaseURLLength     = pluginkit.MaxMetaBaseURLLength
	MaxRejectedBodyBytes     = pluginkit.MaxRejectedBodyBytes
	ProtocolOpenAIImage      = pluginkit.ProtocolOpenAIImage
	ProviderConverter        = pluginkit.ProviderConverter
	ReplyHook                = pluginkit.ReplyHook
	ReportHook               = pluginkit.ReportHook

	RouteMissingCollect          = pluginkit.RouteMissingCollect
	RouteUpstreamErrorStructured = pluginkit.RouteUpstreamErrorStructured

	RouteTypeDynamic       = pluginkit.RouteTypeDynamic
	RouteTypeQuery         = pluginkit.RouteTypeQuery
	RouteTypeRead          = pluginkit.RouteTypeRead
	RouteTypeSubmit        = pluginkit.RouteTypeSubmit
	TransformErrorCanceled = pluginkit.TransformErrorCanceled
	TransformErrorFailed   = pluginkit.TransformErrorFailed
	TransformErrorMemory   = pluginkit.TransformErrorMemory
	TransformErrorResult   = pluginkit.TransformErrorResult
	TransformErrorThrow    = pluginkit.TransformErrorThrow
	TransformErrorTimeout  = pluginkit.TransformErrorTimeout
	UpstreamKindNewAPI     = pluginkit.UpstreamKindNewAPI
	UpstreamKindVendor     = pluginkit.UpstreamKindVendor
)

var (
	ErrCallAdmissionTimeout     = pluginkit.ErrCallAdmissionTimeout
	ErrCallTimeout              = pluginkit.ErrCallTimeout
	ProviderHooks               = pluginkit.ProviderHooks
	TransformStages             = pluginkit.TransformStages
	ASCIIFold                   = pluginkit.ASCIIFold
	ChannelConfigURL            = pluginkit.ChannelConfigURL
	CloneUsageExamples          = pluginkit.CloneUsageExamples
	CloneUsageSchema            = pluginkit.CloneUsageSchema
	Compile                     = pluginkit.Compile
	CompilePlugin               = pluginkit.CompilePlugin
	DecodeIconDataURI           = pluginkit.DecodeIconDataURI
	FileReference               = pluginkit.FileReference
	HasCapability               = pluginkit.HasCapability
	HostProtocol                = pluginkit.HostProtocol
	HostProtocols               = pluginkit.HostProtocols
	LookupHostProtocolOperation = pluginkit.LookupHostProtocolOperation
	NewJSONState                = pluginkit.NewJSONState
	NormalizeRoutePath          = pluginkit.NormalizeRoutePath
	ParseCredential             = pluginkit.ParseCredential
	ParseFileReference          = pluginkit.ParseFileReference
	PluginRouteBindings         = pluginkit.PluginRouteBindings
	RedactCredentialLines       = pluginkit.RedactCredentialLines
	RelayRouteKey               = pluginkit.RelayRouteKey
	ResolveRouteAction          = pluginkit.ResolveRouteAction
	SetParamOverrideFunc        = pluginkit.SetParamOverrideFunc
	SplitProviderConverter      = pluginkit.SplitProviderConverter
	SupportsHostProtocol        = pluginkit.SupportsHostProtocol
	UTF16Len                    = pluginkit.UTF16Len
	UsesSubmitEventDelta        = pluginkit.UsesSubmitEventDelta
	ValidPluginKey              = pluginkit.ValidPluginKey
	ValidateIconImage           = pluginkit.ValidateIconImage
	ValidateJSONPath            = pluginkit.ValidateJSONPath
	ValidateRequestHeaders      = pluginkit.ValidateRequestHeaders
	ValidateRequestURL          = pluginkit.ValidateRequestURL
	ValidateServiceURL          = pluginkit.ValidateServiceURL
	ValidateV1Meta              = pluginkit.ValidateV1Meta
	WithFetcher                 = pluginkit.WithFetcher
	WithOIDCVerifier            = pluginkit.WithOIDCVerifier
)
