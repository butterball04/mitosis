terraform {
  required_version = ">= 1.0"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.54"
    }
  }
}

provider "aws" {
  region = var.aws_region
}

# --- Data sources ---

data "aws_vpc" "staging" {
  id = var.vpc_id
}

data "aws_subnet" "mitosis" {
  id = var.subnet_id
}

# --- Security Group ---

resource "aws_security_group" "mitosis" {
  name        = "mitosis-branch-host"
  description = "Security group for mitosis branch host"
  vpc_id      = var.vpc_id

  dynamic "ingress" {
    for_each = length(var.ssh_cidrs) > 0 ? [1] : []
    content {
      description = "Optional SSH break-glass access"
      from_port   = 22
      to_port     = 22
      protocol    = "tcp"
      cidr_blocks = var.ssh_cidrs
    }
  }

  dynamic "ingress" {
    for_each = length(var.allowed_cidrs) > 0 ? [1] : []
    content {
      description = "Optional direct Mitosis API access"
      from_port   = 8400
      to_port     = 8400
      protocol    = "tcp"
      cidr_blocks = var.allowed_cidrs
    }
  }

  dynamic "ingress" {
    for_each = length(var.allowed_cidrs) > 0 ? [1] : []
    content {
      description = "Optional direct branch MySQL access"
      from_port   = 4001
      to_port     = 4050
      protocol    = "tcp"
      cidr_blocks = var.allowed_cidrs
    }
  }

  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }

  tags = {
    Name    = "mitosis-branch-host"
    Project = "mitosis"
  }
}

resource "aws_security_group_rule" "source_mysql_from_mitosis" {
  count                    = var.source_security_group_id == null ? 0 : 1
  type                     = "ingress"
  description              = "MySQL from Mitosis branch host"
  from_port                = var.source_port
  to_port                  = var.source_port
  protocol                 = "tcp"
  security_group_id        = var.source_security_group_id
  source_security_group_id = aws_security_group.mitosis.id
}

# --- Systems Manager access ---

resource "aws_iam_role" "mitosis" {
  name_prefix = "mitosis-branch-host-"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect = "Allow"
      Principal = {
        Service = "ec2.amazonaws.com"
      }
      Action = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_role_policy_attachment" "ssm" {
  role       = aws_iam_role.mitosis.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

resource "aws_iam_role_policy" "mitosis_secrets" {
  count = length(var.secret_parameter_arns) == 0 ? 0 : 1

  name_prefix = "mitosis-secret-read-"
  role        = aws_iam_role.mitosis.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = concat(
      [{
        Effect   = "Allow"
        Action   = ["ssm:GetParameter", "ssm:GetParameters"]
        Resource = var.secret_parameter_arns
      }],
      length(var.secret_kms_key_arns) == 0 ? [] : [{
        Effect   = "Allow"
        Action   = ["kms:Decrypt"]
        Resource = var.secret_kms_key_arns
      }]
    )
  })
}

resource "aws_iam_instance_profile" "mitosis" {
  name_prefix = "mitosis-branch-host-"
  role        = aws_iam_role.mitosis.name
}

# --- EC2 Instance ---

resource "aws_instance" "mitosis" {
  ami                    = var.ami_id
  instance_type          = var.instance_type
  key_name               = var.key_name
  iam_instance_profile   = aws_iam_instance_profile.mitosis.name
  subnet_id              = var.subnet_id
  vpc_security_group_ids = [aws_security_group.mitosis.id]

  associate_public_ip_address = var.associate_public_ip

  root_block_device {
    volume_size = 20
    volume_type = "gp3"
    encrypted   = true
  }

  user_data = templatefile("${path.module}/user-data.sh", {
    ebs_device      = var.ebs_device
    mitosis_version = var.mitosis_version
  })

  tags = {
    Name    = "mitosis-branch-host"
    Project = "mitosis"
  }
}

# --- EBS Volume for ZFS ---

resource "aws_ebs_volume" "zfs" {
  availability_zone = data.aws_subnet.mitosis.availability_zone
  size              = var.ebs_zfs_size_gb
  type              = "gp3"
  encrypted         = true

  tags = {
    Name    = "mitosis-zfs-pool"
    Project = "mitosis"
  }
}

resource "aws_volume_attachment" "zfs" {
  device_name = var.ebs_device
  volume_id   = aws_ebs_volume.zfs.id
  instance_id = aws_instance.mitosis.id
}
