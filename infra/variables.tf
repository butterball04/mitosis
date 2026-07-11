variable "aws_region" {
  description = "AWS region"
  type        = string
  default     = "ap-northeast-1"
}

variable "vpc_id" {
  description = "Staging VPC ID"
  type        = string
}

variable "subnet_id" {
  description = "Subnet to launch the instance in"
  type        = string
}

variable "ami_id" {
  description = "Ubuntu 22.04 ARM64 AMI ID"
  type        = string
}

variable "instance_type" {
  description = "EC2 instance type"
  type        = string
  default     = "t4g.medium"
}

variable "key_name" {
  description = "Optional SSH key pair name; SSM is the default access path"
  type        = string
  default     = null
}

variable "allowed_cidrs" {
  description = "Optional CIDRs allowed to access the API and branch ports directly"
  type        = list(string)
  default     = []
}

variable "source_security_group_id" {
  description = "Optional RDS/Aurora security group that should accept MySQL from Mitosis"
  type        = string
  default     = null
}

variable "source_port" {
  description = "Source MySQL port"
  type        = number
  default     = 3306
}

variable "associate_public_ip" {
  description = "Associate a public IP address"
  type        = bool
  default     = false
}

variable "ebs_zfs_size_gb" {
  description = "Size of EBS volume for ZFS pool in GB"
  type        = number
  default     = 20
}

variable "ssh_cidrs" {
  description = "CIDRs allowed SSH access (temporary, for deployment)"
  type        = list(string)
  default     = []
}

variable "ebs_device" {
  description = "Device name for EBS volume attachment"
  type        = string
  default     = "/dev/xvdf"
}

variable "mitosis_version" {
  description = "Version tag installed during boot (default: latest)"
  type        = string
  default     = "latest"
}

variable "secret_parameter_arns" {
  description = "SSM SecureString parameter ARNs the Mitosis daemon may read"
  type        = list(string)
  default     = []
}

variable "secret_kms_key_arns" {
  description = "Optional customer-managed KMS key ARNs used by the SecureString parameters"
  type        = list(string)
  default     = []
}
