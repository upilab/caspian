[Home](../../README.md) > [Understand Caspian](../understand.md) > Images

# Images

An image contains the system that a VM starts with: Linux, and the packages and tools of your project. All instances of a project can use the same image. Each instance keeps its own changes on its own disks.

![Caspian builds the image hello:1 from the base image, which is Linux, and the Containerfile with your packages and tools. The image is read-only, and the instances main and review share it. Each instance has its own system changes, which recreate resets, and its own /work and home, which recreate keeps.](../images/images.drawio.png)

## 1. How an image is built

Every org has a base image. The file `caspian/image/Containerfile` in your project describes what to add to it. The key `project.image` sets the name and the version of the result, such as `hello:1`.

Caspian builds the image when you create an instance and the image does not exist yet. After that, it uses the existing one.

## 2. What instances share

Instances share only the image, which is read-only. If you install a package in `main`, it does not appear in `review`. The same is true for the files in `/work` and in your home directory.

## 3. Change the image

If you only edit the Containerfile, nothing happens: Caspian keeps using the existing image. To apply a change:

1. Change the [packages or tools](../configuration/tools.md), and raise the version in `project.image`, for example to `hello:2`.
2. Run `caspian recreate main`. This builds the new image and moves `main` to it. Running programs end, and the system is reset. `/work` and your home directory are kept.
3. Do the same for the other instances. `caspian status` shows `behind` for an instance that still uses another version.

To go back, set `project.image` to the previous version and recreate the instance.

## 4. Rebuild an image

To get newer packages without a new version, build the same version again:

```sh
caspian image build --force --no-cache
```

Without `--no-cache`, Caspian reuses the steps of earlier builds, with the packages from then.

> [!CAUTION]
> `--force` recreates **every instance that uses the image**. Running programs end, and changes outside `/work` and your home directory are lost.

## 5. Remove old images

`caspian cleanup` removes the images that no instance uses and no `caspian.yaml` names, and what is left of old versions of Caspian and interrupted builds. It never removes an instance. `caspian cleanup --dry-run` only lists what it would remove.

If Caspian cannot read the configuration of a project, it keeps all images of that org.
