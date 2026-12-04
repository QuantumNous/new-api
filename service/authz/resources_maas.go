package authz

const (
	ResourceMaaSCatalog = "maas.catalog"

	ActionPublish = "publish"
)

var (
	MaaSCatalogRead    = Permission{Resource: ResourceMaaSCatalog, Action: ActionRead}
	MaaSCatalogWrite   = Permission{Resource: ResourceMaaSCatalog, Action: ActionWrite}
	MaaSCatalogPublish = Permission{Resource: ResourceMaaSCatalog, Action: ActionPublish}
)

func init() {
	RegisterResource(ResourceDefinition{
		Resource: ResourceMaaSCatalog,
		LabelKey: "MaaS Model Catalog",
		Actions: []ActionDefinition{
			{
				Action:         ActionRead,
				LabelKey:       "Read MaaS catalog",
				DescriptionKey: "View MaaS model products, catalog models, revisions, bindings, and capability verifications.",
			},
			{
				Action:         ActionWrite,
				LabelKey:       "Manage MaaS catalog",
				DescriptionKey: "Create and edit MaaS model products, catalog models, revisions, and endpoint bindings.",
			},
			{
				Action:         ActionPublish,
				LabelKey:       "Publish MaaS catalog models",
				DescriptionKey: "Publish or unpublish MaaS catalog models and revisions.",
			},
		},
	})
}
