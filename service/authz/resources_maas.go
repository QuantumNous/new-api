package authz

const (
	ResourceMaaSCatalog = "maas.catalog"
	ResourceMaaSBilling = "maas.billing"

	ActionPublish = "publish"
)

var (
	MaaSCatalogRead    = Permission{Resource: ResourceMaaSCatalog, Action: ActionRead}
	MaaSCatalogWrite   = Permission{Resource: ResourceMaaSCatalog, Action: ActionWrite}
	MaaSCatalogPublish = Permission{Resource: ResourceMaaSCatalog, Action: ActionPublish}

	MaaSBillingRead    = Permission{Resource: ResourceMaaSBilling, Action: ActionRead}
	MaaSBillingWrite   = Permission{Resource: ResourceMaaSBilling, Action: ActionWrite}
	MaaSBillingPublish = Permission{Resource: ResourceMaaSBilling, Action: ActionPublish}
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
	RegisterResource(ResourceDefinition{
		Resource: ResourceMaaSBilling,
		LabelKey: "MaaS Billing & Pricing",
		Actions: []ActionDefinition{
			{
				Action:         ActionRead,
				LabelKey:       "Read MaaS billing",
				DescriptionKey: "View MaaS price revisions, margin summaries, anti-inversion checks, and stuck payment reports.",
			},
			{
				Action:         ActionWrite,
				LabelKey:       "Manage MaaS billing",
				DescriptionKey: "Create MaaS price revisions, record organization deposits, run billing reconciliation, and replay outbox events.",
			},
			{
				Action:         ActionPublish,
				LabelKey:       "Publish MaaS pricing",
				DescriptionKey: "Publish MaaS sale and cost price revisions.",
			},
		},
	})
}
