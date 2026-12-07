package alexa

// GraphQL documents the Alexa service expects.
// Operation and variable names must stay exactly as they are.

// queryEndpointsSummary selects only what tables and name resolution read.
// It returns about an eighth of queryEndpointsFull's bytes. The operation
// name and the endpoints(...) arguments match the full document.
// applianceNetworkState is a JSON scalar, so it takes no sub-selection.
const queryEndpointsSummary = `query CustomerSmartHome {
  endpoints(endpointsQueryParams: { paginationParams: { disablePagination: true } }) {
    items {
      endpointId
      id
      friendlyName
      displayCategories { all { value } }
      friendlyNameObject { value { text } }
      legacyIdentifiers {
        dmsIdentifier {
          deviceType { type value { text } }
          deviceSerialNumber { type value { text } }
        }
      }
      isEnabled
      serialNumber { type value { text } }
      legacyAppliance { applianceId isEnabled applianceNetworkState }
    }
  }
}`

// queryEndpointsFull is the document the web app sends. Its legacyAppliance
// selection is most of the response; --raw prints it.
const queryEndpointsFull = `query CustomerSmartHome {
  endpoints(endpointsQueryParams: { paginationParams: { disablePagination: true } }) {
    items {
      endpointId
      id
      friendlyName
      associatedUnits { id }
      displayCategories { all { value } primary { value } }
      description { type value { text } }
      friendlyNameObject { value { text } }
      legacyIdentifiers {
        chrsIdentifier { entityId }
        dmsIdentifier {
          deviceType { type value { text } }
          deviceSerialNumber { type value { text } }
        }
      }
      isEnabled
      serialNumber { type value { text } }
      softwareVersion { type value { text } }
      legacyAppliance {
        applianceId
        applianceTypes
        endpointTypeId
        friendlyName
        friendlyDescription
        manufacturerName
        connectedVia
        modelName
        entityId
        actions
        mergedApplianceIds
        capabilities
        applianceNetworkState
        version
        isEnabled
        customerDefinedDeviceType
        customerPreference
        alexaDeviceIdentifierList
        aliases
        driverIdentity
        additionalApplianceDetails
        isConsentRequired
        applianceKey
        appliancePairs
        deduplicatedPairs
        entityPairs
        deduplicatedAliasesByEntityId
        relations
      }
    }
  }
}`

const queryListDeviceGroups = `query listDeviceGroups {
  listDeviceGroups(listDeviceGroupsInput: {}) {
    deviceGroups {
      id
      friendlyName { value { text } }
      memberDevices {
        items {
          id
          friendlyNameObject { value { text } }
          dmsIdentifier { deviceType dsn }
        }
      }
      speakerConfiguration { selectedSpeakers { endpointId } }
    }
  }
}`

// queryAuthProbe is the smallest listDeviceGroups query. auth status sends
// it to check that a POST with the csrf header authenticates.
const queryAuthProbe = `query listDeviceGroups {
  listDeviceGroups(listDeviceGroupsInput: {}) {
    deviceGroups { id }
  }
}`

const mutationAddDevicesToGroup = `mutation addDevicesToGroup($deviceGroupId: String!, $memberDeviceIds: [String!]) {
  updateDeviceGroup(
    updateDeviceGroupInput: {
      deviceGroupId: $deviceGroupId
      memberDeviceIds: $memberDeviceIds
      memberDeviceIdsUpdateOperation: ADD
    }
  ) {
    deviceGroup {
      id
      friendlyName { value { text } }
      memberDevices { items { id } }
      childDeviceGroups { id }
    }
  }
}`

const mutationRemoveDeviceFromGroup = `mutation removeDeviceFromGroup($deviceGroupId: String!, $memberDeviceIds: [String!]) {
  updateDeviceGroup(
    updateDeviceGroupInput: {
      deviceGroupId: $deviceGroupId
      memberDeviceIds: $memberDeviceIds
      memberDeviceIdsUpdateOperation: REMOVE
    }
  ) {
    deviceGroup { id }
  }
}`

const mutationReplaceDevicesInGroup = `mutation replaceDevicesInGroup($deviceGroupId: String!, $memberDeviceIds: [String!]) {
  updateDeviceGroup(
    updateDeviceGroupInput: {
      deviceGroupId: $deviceGroupId
      memberDeviceIds: $memberDeviceIds
      memberDeviceIdsUpdateOperation: REPLACE
    }
  ) {
    deviceGroup {
      id
      friendlyName { value { text } }
      memberDevices { items { id } }
      childDeviceGroups { id }
    }
  }
}`

const mutationUpdateDeviceGroupFriendlyName = `mutation updateDeviceGroupFriendlyName($deviceGroupId: String!, $friendlyName: String!) {
  updateDeviceGroup(updateDeviceGroupInput: { deviceGroupId: $deviceGroupId, friendlyName: $friendlyName }) {
    deviceGroup { id friendlyName { value { text } } }
  }
}`

const mutationDeleteDeviceGroup = `mutation deleteDeviceGroup($deviceGroupId: String!) {
  deleteDeviceGroup(deleteDeviceGroupInput: { deviceGroupId: $deviceGroupId }) { deviceGroupId }
}`

const mutationCreateDeviceGroup = `mutation createDeviceGroup($friendlyName: String!, $memberDeviceIds: [String!], $childDeviceGroupIds: [String!], $homeIds: [HomeId!]) {
  createDeviceGroup(
    createDeviceGroupInput: {
      friendlyName: $friendlyName
      memberDeviceIds: $memberDeviceIds
      childDeviceGroupIds: $childDeviceGroupIds
      homeIds: $homeIds
    }
  ) {
    deviceGroup {
      id
      friendlyName { type value { text } }
      memberDevices { items { id } }
      childDeviceGroups { id }
    }
  }
}`

const mutationSetEndpointFriendlyName = `mutation SetEndpointFriendlyName($input: SetEndpointFriendlyNameInput!) {
  setEndpointFriendlyName(input: $input) {
    endpoint { id friendlyNameObject { value { text } } }
  }
}`

const mutationForgetEndpoint = `mutation forgetEndpoint($endpointId: EndpointId!, $allowDmsBackedEndpoint: Boolean) {
  forgetEndpoint(
    forgetEndpointInput: { endpointId: $endpointId, allowDmsBackedEndpoint: $allowDmsBackedEndpoint }
  ) {
    endpointId
  }
}`

const mutationDeregisterEndpoint = `mutation deregisterEndpoint($endpointId: EndpointId!, $deregistrationReason: String) {
  deregisterEndpoint(
    deregisterEndpointInput: { endpointId: $endpointId, deregistrationReason: $deregistrationReason }
  ) {
    endpointId
    error { code message }
  }
}`

const mutationDeleteAutomation = `mutation deleteAutomation($input: DeleteAutomationInput!) {
  deleteAutomation(input: $input) { automationId }
}`

// queryEndpointFeatures is alexapy's ENDPOINT_FEATURES_QUERY
// (alexapy/smart_home_state.py), copied verbatim. It reads the current
// state of up to EndpointStateBatch endpoints.
const queryEndpointFeatures = `query getEndpointFeatures($endpointIds: [String]!) {
  listEndpoints(listEndpointsInput: {
    latencyTolerance: LOW, endpointIds: $endpointIds, includeHouseholdDevices: true
  }) {
    endpoints {
      endpointId: id
      features {
        name
        instance
        properties {
          __typename
          ... on TemperatureSensor {
            value { value scale }
            timeOfSample
            timeOfLastChange
          }
          ... on RangeValue { rangeValue { value } timeOfSample timeOfLastChange }
          ... on DetectionState { detectionStateValue timeOfSample timeOfLastChange }
          ... on Power { powerStateValue timeOfSample timeOfLastChange }
          ... on Brightness { brightnessStateValue timeOfSample timeOfLastChange }
          ... on ToggleState { toggleStateValue timeOfSample timeOfLastChange }
          ... on ColorTemperature {
            colorTemperatureInKelvinStateValue
            timeOfSample
            timeOfLastChange
          }
          ... on Color {
            colorStateValue { hue saturation brightness }
            timeOfSample
            timeOfLastChange
          }
        }
      }
    }
  }
}`

// mutationSetEndpointFeatures is alexapy's SET_ENDPOINT_FEATURES_MUTATION
// (alexapy/smart_home_state.py), copied verbatim. It switches power and
// sets brightness, color and color temperature.
const mutationSetEndpointFeatures = `mutation setEndpointFeatures($setEndpointFeaturesInput: SetEndpointFeaturesInput!) {
  setEndpointFeatures(setEndpointFeaturesInput: $setEndpointFeaturesInput) {
    featureControlResponses {
      endpointId featureName instance featureOperationName code
    }
    errors { code message }
  }
}`
