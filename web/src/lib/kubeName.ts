const label = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/
export const validLabel = (value: string) => value.length <= 63 && label.test(value)
export const validResourceName = (value: string) => value.length <= 253 && value.split('.').every(part => label.test(part))
